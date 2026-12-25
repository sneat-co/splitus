package app4splitus

import (
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/dal-go/record"
	"github.com/sneat-co/sneat-ext-contracts/debtus/contract4debtus"
	"github.com/sneat-co/sneat-ext-contracts/splitus/contract4splitus"
	"github.com/sneat-co/splitus/backend/dal4splitus"
	"github.com/sneat-co/splitus/backend/models4splitus"
)

// billServiceStub answers CreateBill with a scripted response.
type billServiceStub struct {
	contract4splitus.BillServiceV1
	respond func(contract4splitus.CreateBillV1Request) (contract4splitus.CreateBillV1Response, error)
}

func (s billServiceStub) CreateBill(_ context.Context, _ string, request contract4splitus.CreateBillV1Request) (contract4splitus.CreateBillV1Response, error) {
	return s.respond(request)
}

func acceptedBill(request contract4splitus.CreateBillV1Request) contract4splitus.CreateBillV1Response {
	now := "2026-09-01T12:00:00Z"
	return contract4splitus.CreateBillV1Response{ContractVersion: contract4splitus.BillContractVersion, Bill: contract4splitus.BillV1{
		CreateBillV1Request: request, Revision: "1", CreatedAt: now, UpdatedAt: now, ResolvedSourceEffects: []contract4splitus.ResolvedSourceEffectV1{},
		Posting: contract4splitus.BillPostingV1{Status: contract4splitus.PostingStatusPending, OperationKey: "op", InputDigest: strings.Repeat("a", 64)},
	}}
}

func TestFinalizedBillPosterRequiresEveryPort(t *testing.T) {
	t.Parallel()
	_, err := NewBillProviderFinalizedBillPoster(nil, fixedBotMemberContactResolver{})
	requireErrorContains(t, err, "bill provider is required")
	_, err = NewBillProviderFinalizedBillPoster(billServiceStub{}, nil)
	requireErrorContains(t, err, "Contactus resolver is required")
}

func contactBill() models4splitus.BotBillReadModel {
	bill := validBotBill(billID1)
	bill.Members[0].ContactID, bill.Members[1].ContactID = "contact-1", "contact-2"
	return bill
}

func TestFinalizedBillPosterRejectsBillsItCannotConvert(t *testing.T) {
	t.Parallel()
	outage := errors.New("Splitus is down")
	accept := func(request contract4splitus.CreateBillV1Request) (contract4splitus.CreateBillV1Response, error) {
		return acceptedBill(request), nil
	}
	for name, tc := range map[string]struct {
		mutate   func(*models4splitus.BotBillReadModel)
		contacts BotMemberContactResolver
		actor    string
		respond  func(contract4splitus.CreateBillV1Request) (contract4splitus.CreateBillV1Response, error)
		want     error
		text     string
	}{
		"invalid bill":      {mutate: func(b *models4splitus.BotBillReadModel) { b.TotalMinor = 0 }, want: ErrBotBillState},
		"draft":             {mutate: func(b *models4splitus.BotBillReadModel) { b.Status = models4splitus.BotBillStatusDraft }, want: ErrBotBillState},
		"no actor":          {actor: "-", want: ErrUnauthorized},
		"one participant":   {mutate: func(b *models4splitus.BotBillReadModel) { b.Members = b.Members[:1] }, text: "2 to 256 participants"},
		"Contactus is down": {contacts: failingContacts{outage}, want: outage, text: `resolve participant "user-1"`},
		"malformed contact": {mutate: func(b *models4splitus.BotBillReadModel) { b.Members[0].ContactID = "a/b" }, text: "resolved contactID"},
		"shared contact":    {mutate: func(b *models4splitus.BotBillReadModel) { b.Members[1].ContactID = "contact-1" }, text: "same Contactus contact"},
		"unbalanced split":  {mutate: func(b *models4splitus.BotBillReadModel) { b.SplitMode = models4splitus.BotSplitModeExactAmount }, text: "do not equal the bill total"},
		"unpaid cent":       {mutate: func(b *models4splitus.BotBillReadModel) { b.Members[0].PaidMinor-- }, text: "paid allocations must equal"},
		"paid sum overflows": {mutate: func(b *models4splitus.BotBillReadModel) {
			b.Members[0].PaidMinor, b.Members[1].PaidMinor = math.MaxInt64, 1
		}, text: "overflows"},
		"title too long": {mutate: func(b *models4splitus.BotBillReadModel) { b.Title = strings.Repeat("t", 257) }, want: contract4splitus.ErrInvalidRequest, text: "convert bot bill"},
		"provider is down": {respond: func(contract4splitus.CreateBillV1Request) (contract4splitus.CreateBillV1Response, error) {
			return contract4splitus.CreateBillV1Response{}, outage
		}, want: outage},
		"incomplete response": {respond: func(contract4splitus.CreateBillV1Request) (contract4splitus.CreateBillV1Response, error) {
			return contract4splitus.CreateBillV1Response{}, nil
		}, text: "canonical Splitus bill response"},
		"response for another bill": {respond: func(request contract4splitus.CreateBillV1Request) (contract4splitus.CreateBillV1Response, error) {
			request.BillID = "another"
			return acceptedBill(request), nil
		}, want: ErrConflict},
	} {
		t.Run(name, func(t *testing.T) {
			bill, actor := contactBill(), "user-1"
			if tc.mutate != nil {
				tc.mutate(&bill)
			}
			if tc.contacts == nil {
				tc.contacts = fixedBotMemberContactResolver{}
			}
			if tc.actor != "" {
				actor = ""
			}
			if tc.respond == nil {
				tc.respond = accept
			}
			poster, err := NewBillProviderFinalizedBillPoster(billServiceStub{respond: tc.respond}, tc.contacts)
			if err != nil {
				t.Fatal(err)
			}
			_, err = poster.PostFinalizedBill(context.Background(), "op", actor, bill)
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			requireErrorContains(t, err, tc.text)
		})
	}
}

func TestFinalizedBillPosterReturnsPendingPostingWithoutDebts(t *testing.T) {
	t.Parallel()
	bill := contactBill()
	bill.Title = ""
	var sent contract4splitus.CreateBillV1Request
	poster, err := NewBillProviderFinalizedBillPoster(billServiceStub{respond: func(request contract4splitus.CreateBillV1Request) (contract4splitus.CreateBillV1Response, error) {
		sent = request
		return acceptedBill(request), nil
	}}, fixedBotMemberContactResolver{})
	if err != nil {
		t.Fatal(err)
	}
	result, err := poster.PostFinalizedBill(context.Background(), "op", "user-1", bill)
	if err != nil || result.Status != contract4debtus.PostingStatusPending || len(result.DebtusBillIDs) != 0 || result.DebtusSource.RecordID != billID1 {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
	if sent.Title != nil || sent.ActualAmount != "1.00" || len(sent.PaidAllocations) != 1 || len(sent.OwedAllocations) != 2 {
		t.Fatalf("request = %+v", sent)
	}
}

func TestBotOwedAllocationsAlwaysReconcileOrFail(t *testing.T) {
	t.Parallel()
	member := func(shares int, owes, adjustment int64) models4splitus.BotBillMember {
		return models4splitus.BotBillMember{Shares: shares, OwesMinor: owes, Adjustment: adjustment}
	}
	const (
		equally    = models4splitus.BotSplitModeEqually
		byShares   = models4splitus.BotSplitModeShares
		percentage = models4splitus.BotSplitModePercentage
		exact      = models4splitus.BotSplitModeExactAmount
	)
	for name, tc := range map[string]struct {
		mode    models4splitus.BotSplitMode
		total   int64
		members []models4splitus.BotBillMember
		want    []int64
		err     string
	}{
		"percentages resolved to amounts": {percentage, 100, []models4splitus.BotBillMember{member(0, 75, 0), member(0, 25, 0)}, []int64{75, 25}, ""},
		"percentages without amounts":     {percentage, 100, []models4splitus.BotBillMember{member(0, 0, 0), member(0, 0, 0)}, []int64{50, 50}, ""},
		"percentages as shares":           {percentage, 100, []models4splitus.BotBillMember{member(75, 0, 0), member(25, 0, 0)}, []int64{75, 25}, ""},
		"shares without any share":        {byShares, 101, []models4splitus.BotBillMember{member(0, 0, 0), member(0, 0, 0)}, []int64{51, 50}, ""},
		"largest amount":                  {byShares, math.MaxInt64, []models4splitus.BotBillMember{member(1, 0, 0), member(math.MaxInt-1, 0, 0)}, []int64{1, math.MaxInt64 - 1}, ""},
		"negative adjustment":             {equally, 100, []models4splitus.BotBillMember{member(0, 0, -10), member(0, 0, 0)}, []int64{45, 55}, ""},
		"negative shares":                 {byShares, 100, []models4splitus.BotBillMember{member(-1, 0, 0), member(2, 0, 0)}, nil, "non-negative"},
		"shares overflow":                 {byShares, 100, []models4splitus.BotBillMember{member(math.MaxInt, 0, 0), member(1, 0, 0)}, nil, "sum overflows"},
		"exact amounts overflow":          {exact, 100, []models4splitus.BotBillMember{member(0, math.MaxInt64, 0), member(0, 1, 0)}, nil, "sum overflows"},
		"adjustments overflow":            {equally, 100, []models4splitus.BotBillMember{member(0, 0, math.MaxInt64), member(0, 0, 1)}, nil, "sum overflows"},
		"adjusted total overflows":        {equally, 100, []models4splitus.BotBillMember{member(0, 0, math.MinInt64), member(0, 0, 0)}, nil, "difference overflows"},
		"one amount overflows":            {equally, 100, []models4splitus.BotBillMember{member(0, 0, math.MaxInt64), member(0, 0, -math.MaxInt64)}, nil, "sum overflows"},
		"adjustments exceed the total":    {equally, 100, []models4splitus.BotBillMember{member(0, 0, 101), member(0, 0, 0)}, nil, "exceed the bill total"},
		"adjustment exceeds one's part":   {equally, 100, []models4splitus.BotBillMember{member(0, 0, 90), member(0, 0, -30)}, nil, "negative owed amount"},
	} {
		got, err := botOwedAllocations(models4splitus.BotBillReadModel{CreatorUserID: "creator", TotalMinor: tc.total, SplitMode: tc.mode, Members: tc.members})
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%s: allocations = %v, err = %v, want error %q", name, got, err, tc.err)
			}
			continue
		}
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%s: allocations = %v, err = %v, want %v", name, got, err, tc.want)
		}
	}
}

// legacyBots fails one step of the bot lifecycle.
type legacyBots struct {
	BotApplication
	failing string
}

func (b legacyBots) fail(step string) error {
	if b.failing == step {
		return errInjected
	}
	return nil
}

func (b legacyBots) CreateDraft(ctx context.Context, cmd CreateDraftCommand) (models4splitus.BotBillReadModel, error) {
	if err := b.fail("draft"); err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	return b.BotApplication.CreateDraft(ctx, cmd)
}

func (b legacyBots) AddParticipants(ctx context.Context, cmd AddParticipantsCommand) (models4splitus.BotBillReadModel, error) {
	if err := b.fail("participants"); err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	return b.BotApplication.AddParticipants(ctx, cmd)
}

func (b legacyBots) FinalizeBill(ctx context.Context, cmd FinalizeBillCommand) (models4splitus.BotBillReadModel, error) {
	if err := b.fail("finalize"); err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	return b.BotApplication.FinalizeBill(ctx, cmd)
}

func (b legacyBots) PostFinalizedBill(ctx context.Context, cmd PostFinalizedBillCommand) (models4splitus.BotBillReadModel, error) {
	if err := b.fail("post"); err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	return b.BotApplication.PostFinalizedBill(ctx, cmd)
}

func (b legacyBots) ReadBill(ctx context.Context, actorUserID string, ref models4splitus.BillRef) (models4splitus.BotBillReadModel, error) {
	if err := b.fail("read"); err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	return b.BotApplication.ReadBill(ctx, actorUserID, ref)
}

func (b legacyBots) ListBillsForSpace(ctx context.Context, actorUserID, spaceID string) ([]models4splitus.BotBillSummary, error) {
	if err := b.fail("list"); err != nil {
		return nil, err
	}
	return b.BotApplication.ListBillsForSpace(ctx, actorUserID, spaceID)
}

type legacyPorts struct {
	testLegacySplitProjection
	testLegacySplitMemberResolver
	failing string
}

func (p legacyPorts) PostedTransfers(ctx context.Context, actorUserID string, bill models4splitus.BotBillReadModel) ([]LegacySplitTransfer, error) {
	if p.failing == "transfers" {
		return nil, errInjected
	}
	return p.testLegacySplitProjection.PostedTransfers(ctx, actorUserID, bill)
}

func (p legacyPorts) ResolveLegacySplitMembers(ctx context.Context, actorUserID, spaceID string, contactIDs []string) (string, map[string]string, error) {
	if p.failing == "members" {
		return "", nil, errInjected
	}
	return p.testLegacySplitMemberResolver.ResolveLegacySplitMembers(ctx, actorUserID, spaceID, contactIDs)
}

func newLegacyForwarder(t *testing.T, failing string, poster FinalizedBillPoster) (*CompatibilityForwarder, *testBotStore) {
	t.Helper()
	store := newTestBotStore()
	bots, err := NewActiveBotService(store, testBotAuthorizer{}, poster, testSettlementAuthority{})
	if err != nil {
		t.Fatal(err)
	}
	forwarder, err := NewCompatibilityForwarder(legacyBots{BotApplication: bots, failing: failing}, legacyPorts{failing: failing}, legacyPorts{failing: failing})
	if err != nil {
		t.Fatal(err)
	}
	return forwarder, store
}

func legacySplit() LegacyCreateSplitRequest {
	return LegacyCreateSplitRequest{OperationID: "split-1", SpaceID: billSpaceID, BillID: billID1, Title: "Water", Currency: "EUR", Amount: "10.01", ParticipantContactIDs: []string{"contact-2"}}
}

// A percentage split used to be posted to Debtus as an equal split, because
// only its resolved amounts are stored and those were ignored.
func TestLegacyPercentageSplitIsPostedAsRequested(t *testing.T) {
	t.Parallel()
	db := householdDB(t)
	poster, err := NewBillProviderFinalizedBillPoster(newBillProvider(t, db, &scriptedDebtus{}), legacyContacts{})
	if err != nil {
		t.Fatal(err)
	}
	forwarder, _ := newLegacyForwarder(t, "", poster)
	request := legacySplit()
	request.Amount, request.SplitMode = "100.00", models4splitus.BotSplitModePercentage
	request.Shares = []LegacySplitShare{{Percent: "75"}, {ContactID: "contact-2", Percent: "25"}}
	if _, err = forwarder.CreateLegacySplit(asUser(ownerID), ownerID, request); err != nil {
		t.Fatal(err)
	}
	var stored models4splitus.Bill
	if err = db.Get(context.Background(), record.NewRecordWithData(dal4splitus.BillKey(billSpaceID, billID1), &stored)); err != nil {
		t.Fatal(err)
	}
	owed := map[string]int64{}
	for _, allocation := range stored.OwedAllocations {
		owed[allocation.ContactID] = allocation.AmountMinor
	}
	if len(owed) != 2 || owed["owner-contact"] != 7500 || owed["contact-2"] != 2500 {
		t.Fatalf("posted allocation = %v", owed)
	}
}

type legacyContacts struct{}

func (legacyContacts) ResolveBotMemberContactID(_ context.Context, _ string, member models4splitus.BotBillMember) (string, error) {
	if member.ContactID == "" {
		return "owner-contact", nil
	}
	return member.ContactID, nil
}

func TestLegacySplitReportsEveryFailingStep(t *testing.T) {
	t.Parallel()
	for _, step := range []string{"members", "draft", "participants", "finalize", "post", "transfers"} {
		forwarder, _ := newLegacyForwarder(t, step, testPoster{})
		if response, err := forwarder.CreateLegacySplit(context.Background(), "user-1", legacySplit()); !errors.Is(err, errInjected) || response.ID != "" {
			t.Errorf("failed %s: response = %+v, err = %v", step, response, err)
		}
	}
	if _, err := NewCompatibilityForwarder(legacyBots{}, nil, legacyPorts{}); err == nil {
		t.Error("forwarder without a projection was created")
	}
}

func TestLegacySplitRejectsInvalidRequests(t *testing.T) {
	t.Parallel()
	exact := func(shares ...LegacySplitShare) func(*LegacyCreateSplitRequest) {
		return func(r *LegacyCreateSplitRequest) {
			r.SplitMode, r.Shares = models4splitus.BotSplitModeExactAmount, shares
		}
	}
	percentage := func(shares ...LegacySplitShare) func(*LegacyCreateSplitRequest) {
		return func(r *LegacyCreateSplitRequest) {
			r.SplitMode, r.Shares = models4splitus.BotSplitModePercentage, shares
		}
	}
	const huge = "92233720368547758.07"
	for name, tc := range map[string]struct {
		mutate func(*LegacyCreateSplitRequest)
		want   string
	}{
		"amount":                     {func(r *LegacyCreateSplitRequest) { r.Amount = "ten" }, "decimal"},
		"negative fraction":          {func(r *LegacyCreateSplitRequest) { r.Amount = "1.-5" }, "decimal"},
		"no idempotency key":         {func(r *LegacyCreateSplitRequest) { r.OperationID = "" }, "idempotency key"},
		"no participants":            {func(r *LegacyCreateSplitRequest) { r.ParticipantContactIDs = nil }, "at least one participant"},
		"empty participant":          {func(r *LegacyCreateSplitRequest) { r.ParticipantContactIDs = []string{""} }, "contact 0 is empty"},
		"weighted shares":            {func(r *LegacyCreateSplitRequest) { r.SplitMode = models4splitus.BotSplitModeShares }, "weighted-share"},
		"unknown mode":               {func(r *LegacyCreateSplitRequest) { r.SplitMode = "random" }, "unknown legacy split mode"},
		"exact: no payer's share":    {exact(LegacySplitShare{ContactID: "contact-2", Amount: "10.01"}), "one entry per participant"},
		"exact: stranger":            {exact(LegacySplitShare{}, LegacySplitShare{ContactID: "stranger"}), "unknown contact"},
		"exact: invalid amount":      {exact(LegacySplitShare{Amount: "-1"}, LegacySplitShare{ContactID: "contact-2", Amount: "11.01"}), "invalid exact share"},
		"exact: overflow":            {exact(LegacySplitShare{Amount: huge}, LegacySplitShare{ContactID: "contact-2", Amount: huge}), "overflow"},
		"exact: a cent short":        {exact(LegacySplitShare{Amount: "5"}, LegacySplitShare{ContactID: "contact-2", Amount: "5"}), "do not reconcile"},
		"percentage: repeated share": {percentage(LegacySplitShare{Percent: "50"}, LegacySplitShare{Percent: "50"}), "duplicate share"},
		"percentage: invalid":        {percentage(LegacySplitShare{Percent: "50"}, LegacySplitShare{ContactID: "contact-2", Percent: "half"}), "invalid percentage share"},
		"percentage: overflow":       {percentage(LegacySplitShare{Percent: huge}, LegacySplitShare{ContactID: "contact-2", Percent: "0"}), "overflow"},
		"percentage: not 100":        {percentage(LegacySplitShare{Percent: "50"}, LegacySplitShare{ContactID: "contact-2", Percent: "49.99"}), "must total 100.00"},
	} {
		forwarder, store := newLegacyForwarder(t, "", testPoster{})
		request := legacySplit()
		tc.mutate(&request)
		if _, err := forwarder.CreateLegacySplit(context.Background(), "user-1", request); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error = %v, want %q", name, err, tc.want)
		}
		if len(store.bills) != 0 {
			t.Errorf("%s: rejected split was stored", name)
		}
	}
}

func TestLegacySplitsKeepEveryMinorUnit(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		mode   models4splitus.BotSplitMode
		shares []LegacySplitShare
		want   []int64
	}{
		"default is equal": {"", nil, []int64{501, 500}},
		"exact amounts":    {models4splitus.BotSplitModeExactAmount, []LegacySplitShare{{ContactID: "contact-2", Amount: "0.01"}, {Amount: "10"}}, []int64{1000, 1}},
	} {
		forwarder, store := newLegacyForwarder(t, "", testPoster{})
		request := legacySplit()
		request.SplitMode, request.Shares = tc.mode, tc.shares
		response, err := forwarder.CreateLegacySplit(context.Background(), "user-1", request)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		bill := store.bills[models4splitus.BillRef{SpaceID: billSpaceID, BillID: response.ID}]
		if bill.TotalMinor != 1001 || bill.Members[0].PaidMinor != 1001 || bill.Members[0].OwesMinor != tc.want[0] || bill.Members[1].OwesMinor != tc.want[1] {
			t.Errorf("%s: bill = %+v", name, bill)
		}
	}
}

func TestLegacyBillsAreCreatedAndReadThroughTheBotLifecycle(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	forwarder, store := newLegacyForwarder(t, "", testPoster{})
	request := LegacyCreateBillRequest{SpaceID: billSpaceID, Title: "Taxi", Currency: "EUR", TotalMinor: 100, Members: []LegacyBillMember{{UserID: "user-1", PaidMinor: 100}}}
	if _, err := forwarder.CreateLegacyBill(ctx, "user-1", request); err == nil {
		t.Fatal("bill without an idempotency key was accepted")
	}
	request.OperationID = "bill-operation"
	bill, err := forwarder.CreateLegacyBill(ctx, "user-1", request)
	if err != nil || bill.Ref.BillID != "legacy-"+opaqueDigest("bill-operation") || bill.SplitMode != models4splitus.BotSplitModeEqually || len(bill.Members) != 1 || bill.Members[0].PaidMinor != 100 {
		t.Fatalf("bill = %+v, err = %v", bill, err)
	}
	invalid := request
	invalid.Members = append(invalid.Members, LegacyBillMember{Name: "Nobody"})
	_, err = forwarder.CreateLegacyBill(ctx, "user-1", invalid)
	requireErrorContains(t, err, "legacy member 1 requires userID or contactID")

	read, err := forwarder.ReadLegacyBill(ctx, "user-1", bill.Ref.BillID)
	if err != nil || read.Title != "Taxi" {
		t.Fatalf("read bill = %+v, err = %v", read, err)
	}
	if _, err = forwarder.ReadLegacyBill(ctx, "user-1", "unknown"); err == nil {
		t.Fatal("unknown legacy bill was read")
	}
	split, err := forwarder.ReadLegacySplit(ctx, "user-1", billSpaceID, bill.Ref.BillID)
	want, _ := testLegacySplitProjection{}.ProjectSplit(ctx, "user-1", read)
	if err != nil || split.ID != want.ID || split.ID == "" {
		t.Fatalf("split = %+v, err = %v, want %+v", split, err, want)
	}
	if _, err = forwarder.ReadLegacySplit(ctx, "user-1", billSpaceID, "unknown"); !errors.Is(err, ErrBotBillNotFound) {
		t.Fatalf("unknown split error = %v", err)
	}
	splits, err := forwarder.ListLegacySplits(ctx, "user-1", billSpaceID)
	if err != nil || len(splits) != 1 || splits[0] != (LegacySplitSummary{ID: bill.Ref.BillID, Title: "Taxi", AmountMinor: 100, Currency: "EUR", Status: string(models4splitus.BotBillStatusDraft), MembersCount: 1}) {
		t.Fatalf("splits = %+v, err = %v", splits, err)
	}
	for _, failing := range []string{"list", "read"} {
		broken, _ := newLegacyForwarder(t, failing, testPoster{})
		broken.bots = legacyBots{BotApplication: forwarder.bots, failing: failing}
		if _, err = broken.ListLegacySplits(ctx, "user-1", billSpaceID); !errors.Is(err, errInjected) {
			t.Errorf("failed %s: error = %v", failing, err)
		}
	}
	if len(store.bills) != 1 {
		t.Fatalf("stored bills = %+v", store.bills)
	}
}
