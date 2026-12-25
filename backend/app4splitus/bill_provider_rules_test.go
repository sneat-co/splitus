package app4splitus

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/sneat-core-modules/spaceus/dbo4spaceus"
	"github.com/sneat-co/sneat-ext-contracts/calendarius/calendariusmodels"
	"github.com/sneat-co/sneat-ext-contracts/debtus/contract4debtus"
	"github.com/sneat-co/sneat-ext-contracts/splitus/contract4splitus"
	"github.com/sneat-co/splitus/backend/models4splitus"
)

func getBillRequest() contract4splitus.GetBillV1Request {
	return contract4splitus.GetBillV1Request{ContractVersion: contract4splitus.BillContractVersion, SpaceID: billSpaceID, BillID: billID1}
}

func listBillsRequest(pageSize int) contract4splitus.ListBillsV1Request {
	return contract4splitus.ListBillsV1Request{ContractVersion: contract4splitus.BillContractVersion, SpaceID: billSpaceID, PageSize: pageSize}
}

func TestNewBillProviderV1RequiresEveryPort(t *testing.T) {
	t.Parallel()
	service := &Service{db: &faultDB{}, obligations: &scriptedDebtus{}}
	for want, build := range map[string]func() (*BillProviderV1, error){
		"Splitus service": func() (*BillProviderV1, error) {
			return NewBillProviderV1(nil, testBillProviderAuthority{}, fixedActorContactResolver("a"))
		},
		"bill authority": func() (*BillProviderV1, error) {
			return NewBillProviderV1(service, nil, fixedActorContactResolver("a"))
		},
		"actor-contact resolver": func() (*BillProviderV1, error) { return NewBillProviderV1(service, testBillProviderAuthority{}, nil) },
	} {
		provider, err := build()
		if provider != nil {
			t.Errorf("provider without %s was created", want)
		}
		requireErrorContains(t, err, want)
	}
}

func TestPublicBillOperationsReportEveryStorageFailure(t *testing.T) {
	t.Parallel()
	var debtus *scriptedDebtus
	stored := func(t *testing.T) (db dal.DB) {
		db, debtus = postedBill(t, electricityBill())
		return db
	}
	empty := func(t *testing.T) dal.DB {
		debtus = &scriptedDebtus{}
		return householdDB(t)
	}
	for name, tc := range map[string]struct {
		seed func(*testing.T) dal.DB
		call func(*BillProviderV1) error
	}{
		"create": {empty, func(p *BillProviderV1) error {
			_, err := p.CreateBill(asUser(ownerID), ownerID, electricityBill())
			return err
		}},
		"replay": {stored, func(p *BillProviderV1) error {
			_, err := p.CreateBill(asUser(ownerID), ownerID, electricityBill())
			return err
		}},
		"get": {stored, func(p *BillProviderV1) error {
			_, err := p.GetBill(asUser(flatmateID), flatmateID, getBillRequest())
			return err
		}},
		"list": {stored, func(p *BillProviderV1) error {
			_, err := p.ListBills(asUser(flatmateID), flatmateID, listBillsRequest(10))
			return err
		}},
		"list details": {stored, func(p *BillProviderV1) error {
			_, _, err := p.ListBillDetails(asUser(flatmateID), flatmateID, listBillsRequest(10))
			return err
		}},
	} {
		t.Run(name, func(t *testing.T) { // not parallel: seed and call share debtus
			// The Space authority reports a failed read as a denied reservation.
			requireStorageFailuresReported(t, tc.seed, func(db dal.DB) error { return tc.call(newBillProvider(t, db, debtus)) }, ErrUnauthorized, ErrProjectionUnavailable)
		})
	}
}

func TestCreateBillStoresOptionalSourceComparisons(t *testing.T) {
	t.Parallel()
	expected, standing := contract4splitus.ExactDecimalString("120.00"), contract4splitus.ExactDecimalString("10.05")
	request := electricityBill()
	request.RecurringOccurrence.ExpectedAmount, request.RecurringOccurrence.StandingChargeAmount = &expected, &standing
	request.RecurringOccurrence.PreviousComparable = &contract4splitus.PreviousComparableBillV1{BillID: "bill-2026-08", ActualAmount: "130.10", Comparison: contract4splitus.ExpectedActualDecreased}
	db, debtus := postedBill(t, request)
	got, err := newBillProvider(t, db, debtus).GetBill(asUser(flatmateID), flatmateID, getBillRequest())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Bill.RecurringOccurrence, request.RecurringOccurrence) {
		t.Fatalf("occurrence = %+v, want %+v", got.Bill.RecurringOccurrence, request.RecurringOccurrence)
	}
	changed := request
	occurrence := *request.RecurringOccurrence
	previous := *occurrence.PreviousComparable
	previous.BillID = "bill-2026-07"
	occurrence.PreviousComparable, changed.RecurringOccurrence = &previous, &occurrence
	if _, err = newBillProvider(t, db, debtus).CreateBill(asUser(ownerID), ownerID, changed); !errors.Is(err, ErrConflict) {
		t.Fatalf("same bill with another previous bill: %v", err)
	}
}

func TestBillShowsTheContactsOfItsSource(t *testing.T) {
	t.Parallel()
	provider := newBillProvider(t, householdDB(t), &scriptedDebtus{})
	provider.service.charges = nil
	provider.service.occurrences = occurrenceWith(func(c *calendariusmodels.FinancialOccurrenceCandidate) {
		c.ContactLinks = []calendariusmodels.FinancialOccurrenceContactLink{{ContactID: "child-1", Roles: []string{"participant"}}}
	})
	request := electricityBill()
	request.RecurringOccurrence.ChargeID = ""
	response, err := provider.CreateBill(asUser(ownerID), ownerID, request)
	if err != nil {
		t.Fatal(err)
	}
	if effects := response.Bill.ResolvedSourceEffects; len(effects) != 1 || effects[0].ExpectedAmount != "120.00" || !reflect.DeepEqual(effects[0].ContactLinks, []contract4splitus.SourceContactLinkV1{{ContactID: "child-1", Roles: []string{"participant"}}}) {
		t.Fatalf("source effects = %+v", effects)
	}
}

func TestNormalizeExpectedComparison(t *testing.T) {
	t.Parallel()
	amount := func(value contract4splitus.ExactDecimalString) *contract4splitus.ExactDecimalString { return &value }
	for name, tc := range map[string]struct {
		expected *contract4splitus.ExactDecimalString
		want     contract4splitus.ExpectedActualComparison
	}{
		"no expected amount": {nil, contract4splitus.ExpectedActualNotAvailable},
		"higher":             {amount("125.33"), contract4splitus.ExpectedActualIncreased},
		"equal":              {amount("125.34"), contract4splitus.ExpectedActualMatches},
		"lower":              {amount("125.35"), contract4splitus.ExpectedActualDecreased},
	} {
		request := electricityBill()
		request.RecurringOccurrence.ExpectedAmount, request.RecurringOccurrence.ExpectedComparison = tc.expected, ""
		command, err := createCommand(request)
		if err != nil || command.RecurringOccurrence.ExpectedComparison != string(tc.want) {
			t.Errorf("%s: comparison = %+v, err = %v", name, command.RecurringOccurrence, err)
		}
	}
}

func TestCreateBillClassifiesFailures(t *testing.T) {
	t.Parallel()
	denied := errors.New("denied by Space")
	for name, tc := range map[string]struct {
		request func(*contract4splitus.CreateBillV1Request)
		setup   func(*BillProviderV1, *scriptedDebtus)
		want    error
		text    string
	}{
		"invalid request": {request: func(r *contract4splitus.CreateBillV1Request) { r.ActualAmount = "1.00" }, want: contract4splitus.ErrInvalidRequest},
		// Valid for the contract, but too long for a Sneat Space.
		"invalid Space": {request: func(r *contract4splitus.CreateBillV1Request) { r.SpaceID = strings.Repeat("s", 31) }, want: contract4splitus.ErrInvalidRequest},
		"save denied":   {setup: func(p *BillProviderV1, _ *scriptedDebtus) { p.authority = scriptedAuthority{save: denied} }, want: ErrUnauthorized, text: denied.Error()},
		"stale source":  {request: func(r *contract4splitus.CreateBillV1Request) { r.RecurringOccurrence.ChargeID = "another" }, want: contract4splitus.ErrInvalidRequest},
		"post denied": {setup: func(p *BillProviderV1, _ *scriptedDebtus) {
			p.authority = scriptedAuthority{BillAuthorizationV1: p.authority, post: denied}
		}, want: ErrProjectionUnavailable, text: "posting authorization changed"},
		"Debtus is down": {setup: func(_ *BillProviderV1, d *scriptedDebtus) {
			d.reply = func(*contract4debtus.ReconcileSourceObligationsResult) error { return errLostReply }
		}, want: ErrProjectionUnavailable, text: errLostReply.Error()},
		"read denied": {setup: func(p *BillProviderV1, _ *scriptedDebtus) {
			p.authority = scriptedAuthority{BillAuthorizationV1: p.authority, read: denied}
		}, want: ErrUnauthorized, text: denied.Error()},
		"settlement unavailable": {setup: func(_ *BillProviderV1, d *scriptedDebtus) {
			d.status = func(*contract4debtus.SourceObligationsStatus) error { return errLostReply }
		}, want: errLostReply, text: "read Debtus settlement for bill " + billID1},
	} {
		t.Run(name, func(t *testing.T) {
			debtus := &scriptedDebtus{}
			provider, request := newBillProvider(t, householdDB(t), debtus), electricityBill()
			if tc.setup != nil {
				tc.setup(provider, debtus)
			}
			if tc.request != nil {
				tc.request(&request)
			}
			_, err := provider.CreateBill(asUser(ownerID), ownerID, request)
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			requireErrorContains(t, err, tc.text)
		})
	}
}

// scriptedAuthority denies the commands that have an error and passes others on.
type scriptedAuthority struct {
	BillAuthorizationV1
	save, read, post error
}

func (a scriptedAuthority) PrepareSaveBill(ctx context.Context, db dal.DB, spaceID, actorID, digest string) (Authorization, error) {
	if a.save != nil {
		return Authorization{}, a.save
	}
	return a.BillAuthorizationV1.PrepareSaveBill(ctx, db, spaceID, actorID, digest)
}

func (a scriptedAuthority) PrepareReadBills(ctx context.Context, db dal.DB, spaceID, actorID, action, digest string) (Authorization, error) {
	if a.read != nil {
		return Authorization{}, a.read
	}
	return a.BillAuthorizationV1.PrepareReadBills(ctx, db, spaceID, actorID, action, digest)
}

func (a scriptedAuthority) PreparePostBill(ctx context.Context, db dal.DB, spaceID, operationKey, actorID string) (Authorization, error) {
	if a.post != nil {
		return Authorization{}, a.post
	}
	return a.BillAuthorizationV1.PreparePostBill(ctx, db, spaceID, operationKey, actorID)
}

func TestCreateBillReportsPostingThatNeedsAttention(t *testing.T) {
	t.Parallel()
	debtus := &scriptedDebtus{reply: func(result *contract4debtus.ReconcileSourceObligationsResult) error {
		*result = contract4debtus.ReconcileSourceObligationsResult{}
		return contract4debtus.ErrRevisionStale
	}}
	response, err := newBillProvider(t, householdDB(t), debtus).CreateBill(asUser(ownerID), ownerID, electricityBill())
	if err != nil {
		t.Fatal(err)
	}
	posting := response.Bill.Posting
	if posting.Status != contract4splitus.PostingStatusAttention || posting.AttentionCode == nil || *posting.AttentionCode != contract4splitus.BillAttentionSourceConflict || response.Bill.Debtus != nil {
		t.Fatalf("posting = %+v, debtus = %+v", posting, response.Bill.Debtus)
	}
}

func TestAttentionCodeClassifiesReasons(t *testing.T) {
	t.Parallel()
	for reason, want := range map[string]contract4splitus.BillAttentionCode{
		"Membership has ended":       contract4splitus.BillAttentionAuthorizationChanged,
		"stale REVISION":             contract4splitus.BillAttentionSourceConflict,
		"obligation mapping differs": contract4splitus.BillAttentionInvalidReceipt,
		"contact is archived":        contract4splitus.BillAttentionProviderRejected,
		"":                           contract4splitus.BillAttentionOperatorAction,
	} {
		if got := attentionCode(reason); got != want {
			t.Errorf("attentionCode(%q) = %q, want %q", reason, got, want)
		}
	}
}

func TestBillReadsRejectForeignCallersAndInvalidRequests(t *testing.T) {
	t.Parallel()
	db, debtus := postedBill(t, electricityBill())
	provider := newBillProvider(t, db, debtus)
	invalidGet, invalidList := getBillRequest(), listBillsRequest(10)
	invalidGet.BillID, invalidList.PageSize = "", 0
	badCursor, unknownSpace := listBillsRequest(10), listBillsRequest(10)
	cursor := "%"
	badCursor.Cursor, unknownSpace.SpaceID = &cursor, "space2"
	missing := getBillRequest()
	missing.BillID = "missing"
	get := func(ctx context.Context, p *BillProviderV1, userID string, request contract4splitus.GetBillV1Request) error {
		_, err := p.GetBill(ctx, userID, request)
		return err
	}
	list := func(ctx context.Context, p *BillProviderV1, userID string, request contract4splitus.ListBillsV1Request) error {
		_, err := p.ListBills(ctx, userID, request)
		return err
	}
	with := func(contacts ActorContactResolver) *BillProviderV1 {
		p := newBillProvider(t, db, debtus)
		p.contacts = contacts
		return p
	}
	readDenied, txDenied := newBillProvider(t, db, debtus), newBillProvider(t, db, debtus)
	readDenied.authority = scriptedAuthority{read: errors.New("denied")}
	txDenied.authority = testBillProviderAuthority{} // hands out no reservation
	for name, tc := range map[string]struct {
		err  error
		want error
	}{
		"get: invalid request":       {get(asUser(ownerID), provider, ownerID, invalidGet), contract4splitus.ErrInvalidRequest},
		"get: another user":          {get(asUser(ownerID), provider, flatmateID, getBillRequest()), ErrUnauthorized},
		"get: outsider":              {get(asUser("outsider"), provider, "outsider", getBillRequest()), ErrUnauthorized},
		"get: missing bill":          {get(asUser(ownerID), provider, ownerID, missing), ErrNotFound},
		"get: denied":                {get(asUser(ownerID), readDenied, ownerID, getBillRequest()), ErrUnauthorized},
		"get: denied at the read":    {get(asUser(ownerID), txDenied, ownerID, getBillRequest()), ErrUnauthorized},
		"list: invalid request":      {list(asUser(ownerID), provider, ownerID, invalidList), contract4splitus.ErrInvalidRequest},
		"list: another user":         {list(asUser(ownerID), provider, flatmateID, listBillsRequest(10)), ErrUnauthorized},
		"list: unknown Space":        {list(asUser(ownerID), provider, ownerID, unknownSpace), ErrUnauthorized},
		"list: denied":               {list(asUser(ownerID), readDenied, ownerID, listBillsRequest(10)), ErrUnauthorized},
		"list: denied at the read":   {list(asUser(ownerID), txDenied, ownerID, listBillsRequest(10)), ErrUnauthorized},
		"list: invalid cursor":       {list(asUser(ownerID), provider, ownerID, badCursor), contract4splitus.ErrInvalidRequest},
		"list: Contactus is down":    {list(asUser(ownerID), with(failingContacts{errLostReply}), ownerID, listBillsRequest(10)), errLostReply},
		"list: malformed contact ID": {list(asUser(ownerID), with(fixedActorContactResolver("")), ownerID, listBillsRequest(10)), nil},
	} {
		if tc.err == nil || tc.want != nil && !errors.Is(tc.err, tc.want) {
			t.Errorf("%s: error = %v, want %v", name, tc.err, tc.want)
		}
	}
}

type failingContacts struct{ err error }

func (r failingContacts) ResolveActorContactID(context.Context, string, string) (string, error) {
	return "", r.err
}

func (r failingContacts) ResolveBotMemberContactID(context.Context, string, models4splitus.BotBillMember) (string, error) {
	return "", r.err
}

func TestListBillsPagesThroughAFilteredCollection(t *testing.T) {
	t.Parallel()
	db, debtus := householdDB(t), &alwaysAppliedDebtus{}
	provider := newBillProvider(t, db, debtus)
	october := electricityBill()
	october.BillID, october.RecurringOccurrence = "bill-3", nil
	october.Utility = &contract4splitus.UtilityDetailsV1{UtilityKind: contract4splitus.UtilityKindElectricity, Period: contract4splitus.BillingPeriodV1{StartDate: "2026-10-01", EndDate: "2026-10-31"}}
	gas := october
	gas.BillID = "bill-4"
	utility := *october.Utility
	utility.UtilityKind = contract4splitus.UtilityKindGas
	gas.Utility = &utility
	for _, request := range []contract4splitus.CreateBillV1Request{electricityBill(), groceryBill("bill-2"), october, gas} {
		if _, err := provider.CreateBill(asUser(ownerID), ownerID, request); err != nil {
			t.Fatal(err)
		}
	}
	collect := func(request contract4splitus.ListBillsV1Request) (pages [][]string) {
		for {
			response, err := provider.ListBills(asUser(flatmateID), flatmateID, request)
			if err != nil {
				t.Fatal(err)
			}
			page := []string{}
			for _, item := range response.Items {
				page = append(page, item.BillID)
				if item.OwnPaidAmount != "100.00" || item.OwnOwedAmount != "62.67" || item.DebtusSettlementStatus == nil {
					t.Errorf("item = %+v", item)
				}
			}
			pages = append(pages, page)
			if response.NextCursor == nil {
				return pages
			}
			request.Cursor = response.NextCursor
		}
	}
	electricity, octoberPeriod := contract4splitus.UtilityKindElectricity, october.Utility.Period
	filtered := listBillsRequest(3)
	filtered.UtilityKind, filtered.Period = &electricity, &octoberPeriod
	for name, tc := range map[string]struct {
		request contract4splitus.ListBillsV1Request
		want    [][]string
	}{
		"all":                      {listBillsRequest(3), [][]string{{"bill-1", "bill-2", "bill-3"}, {"bill-4"}}},
		"exact page":               {listBillsRequest(4), [][]string{{"bill-1", "bill-2", "bill-3", "bill-4"}}},
		"one utility in one month": {filtered, [][]string{{"bill-3"}, {}}},
	} {
		if got := collect(tc.request); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: pages = %v, want %v", name, got, tc.want)
		}
	}
	// A cursor belongs to the listing that returned it.
	page, err := provider.ListBills(asUser(ownerID), ownerID, filtered)
	if err != nil {
		t.Fatal(err)
	}
	unfiltered := listBillsRequest(3)
	unfiltered.Cursor = page.NextCursor
	if _, err = provider.ListBills(asUser(ownerID), ownerID, unfiltered); !errors.Is(err, contract4splitus.ErrInvalidRequest) {
		t.Fatalf("reused cursor error = %v", err)
	}
	provider.contacts = fixedActorContactResolver("contact-of-a-stranger")
	response, err := provider.ListBills(asUser(ownerID), ownerID, listBillsRequest(1))
	if err != nil || response.Items[0].OwnPaidAmount != "0.00" || response.Items[0].OwnOwedAmount != "0.00" {
		t.Fatalf("bills of a member who is not a participant = %+v, err = %v", response, err)
	}
}

// alwaysAppliedDebtus keeps a separate unsettled receipt for every bill.
type alwaysAppliedDebtus struct {
	bills map[string]*canonicalPosterDebtusProvider
}

func (p *alwaysAppliedDebtus) ReconcileSourceObligations(ctx context.Context, request contract4debtus.ReconcileSourceObligationsRequest) (contract4debtus.ReconcileSourceObligationsResult, error) {
	if p.bills == nil {
		p.bills = map[string]*canonicalPosterDebtusProvider{}
	}
	p.bills[request.Source.RecordID] = &canonicalPosterDebtusProvider{}
	return p.bills[request.Source.RecordID].ReconcileSourceObligations(ctx, request)
}

func (p *alwaysAppliedDebtus) GetSourceObligationsStatus(ctx context.Context, request contract4debtus.GetSourceObligationsStatusRequest) (contract4debtus.SourceObligationsStatus, error) {
	return p.bills[request.Source.RecordID].GetSourceObligationsStatus(ctx, request)
}

func (*alwaysAppliedDebtus) ListSourceObligationActivities(context.Context, contract4debtus.ListSourceObligationActivitiesRequest) (contract4debtus.SourceObligationActivitiesPage, error) {
	return contract4debtus.SourceObligationActivitiesPage{}, errors.New("unused")
}

func TestBillCursorRejectsTrailingContent(t *testing.T) {
	t.Parallel()
	request := listBillsRequest(10)
	cursor := encodeBillCursor(request, "bill-10") + "e30" // the cursor is padded to 3 bytes or this is not Base64
	request.Cursor = &cursor
	if after, err := decodeBillCursor(request); !errors.Is(err, contract4splitus.ErrInvalidRequest) {
		t.Fatalf("cursor = %q, err = %v", after, err)
	}
}

func TestBillReadsRejectInconsistentStoredState(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		corrupt func(*testing.T, dal.DB)
		get     string // part of the GetBill error, empty when it succeeds
		list    string // part of the ListBills error, empty when it succeeds
	}{
		"bill of another Space": {func(t *testing.T, db dal.DB) {
			changeBill(t, db, func(b *models4splitus.Bill) { b.SpaceID = "space2" })
		}, ErrConflict.Error(), ErrConflict.Error()},
		"bill without a revision": {func(t *testing.T, db dal.DB) {
			changeBill(t, db, func(b *models4splitus.Bill) { b.LatestRevision = 0 })
		}, ErrConflict.Error(), ErrConflict.Error()},
		"revision with another allocation": {func(t *testing.T, db dal.DB) {
			changeRevision(t, db, func(r *models4splitus.AllocationRevision) { r.AllocationDigest = "other" })
		}, ErrConflict.Error(), ErrConflict.Error()},
		"intent of another operation": {func(t *testing.T, db dal.DB) {
			changeIntent(t, db, func(i *models4splitus.PostingIntent) { i.OperationKey = "other" })
		}, ErrConflict.Error(), ErrConflict.Error()},
		"bill without a total": {func(t *testing.T, db dal.DB) {
			changeBill(t, db, func(b *models4splitus.Bill) { b.TotalMinor = 0 })
		}, ErrConflict.Error(), ErrConflict.Error()},
		"bill of an unknown kind": {func(t *testing.T, db dal.DB) {
			changeBill(t, db, func(b *models4splitus.Bill) { b.BillKind = "loan" })
		}, "invalid stored Splitus bill", "invalid stored Splitus bill"},
		"applied without a receipt": {func(t *testing.T, db dal.DB) {
			changeIntent(t, db, func(i *models4splitus.PostingIntent) { i.AppliedReceipt = nil })
		}, ErrConflict.Error(), "does not match the applied Splitus receipt"},
		"unknown posting status": {func(t *testing.T, db dal.DB) {
			changeIntent(t, db, func(i *models4splitus.PostingIntent) { i.Status = "lost" })
		}, "invalid stored posting", "invalid Splitus bill page"},
		"updated before it was created": {func(t *testing.T, db dal.DB) {
			changeBill(t, db, func(b *models4splitus.Bill) { b.UpdatedAt = b.CreatedAt.Add(-time.Second) })
		}, ErrConflict.Error(), ""},
		"source effect without a price": {func(t *testing.T, db dal.DB) {
			changeBill(t, db, func(b *models4splitus.Bill) { b.ResolvedSourceEffects[0].PriceID = "" })
		}, "invalid persisted Splitus bill", ""},
	} {
		t.Run(name, func(t *testing.T) {
			db, debtus := postedBill(t, electricityBill())
			provider := newBillProvider(t, db, debtus)
			tc.corrupt(t, db)
			_, getErr := provider.GetBill(asUser(ownerID), ownerID, getBillRequest())
			_, listErr := provider.ListBills(asUser(ownerID), ownerID, listBillsRequest(10))
			for operation, check := range map[string]struct {
				err  error
				want string
			}{"get": {getErr, tc.get}, "list": {listErr, tc.list}} {
				if check.want == "" {
					if check.err != nil {
						t.Errorf("%s error = %v", operation, check.err)
					}
					continue
				}
				if check.err == nil || !strings.Contains(check.err.Error(), check.want) {
					t.Errorf("%s error = %v, want %q", operation, check.err, check.want)
				}
			}
			if _, _, err := provider.ListBillDetails(asUser(ownerID), ownerID, listBillsRequest(10)); tc.get != "invalid persisted Splitus bill" && err == nil {
				t.Error("details of an inconsistent bill were returned")
			}
		})
	}
}

func TestCreateBillReplayRejectsAnInvalidStoredBill(t *testing.T) {
	t.Parallel()
	db, debtus := postedBill(t, electricityBill())
	provider := newBillProvider(t, db, debtus)
	changeBill(t, db, func(b *models4splitus.Bill) { b.ResolvedSourceEffects[0].PriceID = "" })
	_, err := provider.CreateBill(asUser(ownerID), ownerID, electricityBill())
	requireErrorContains(t, err, "invalid persisted Splitus bill")
	changeRevision(t, db, func(r *models4splitus.AllocationRevision) { r.AllocationDigest = "other" })
	if _, err = provider.CreateBill(asUser(ownerID), ownerID, electricityBill()); !errors.Is(err, ErrConflict) {
		t.Fatalf("replay over another allocation: %v", err)
	}
}

// Bills stored before the public contract have no contract version, kind,
// operation key, update time or allocation identities.
func TestGetBillReadsBillsStoredBeforeTheContract(t *testing.T) {
	t.Parallel()
	db, debtus := postedBill(t, groceryBill(billID1))
	provider := newBillProvider(t, db, debtus)
	before, err := provider.GetBill(asUser(ownerID), ownerID, getBillRequest())
	if err != nil {
		t.Fatal(err)
	}
	changeBill(t, db, func(b *models4splitus.Bill) {
		b.ContractVersion, b.BillKind, b.OperationKey, b.UpdatedAt, b.PaidAllocations, b.OwedAllocations = 0, "", "", time.Time{}, nil, nil
	})
	after, err := provider.GetBill(asUser(ownerID), ownerID, getBillRequest())
	if err != nil {
		t.Fatal(err)
	}
	amounts := func(allocations []contract4splitus.BillAllocationV1) map[string]contract4splitus.ExactDecimalString {
		result := map[string]contract4splitus.ExactDecimalString{}
		for _, allocation := range allocations {
			result[allocation.ContactID] = allocation.Amount
		}
		return result
	}
	if !reflect.DeepEqual(amounts(before.Bill.PaidAllocations), amounts(after.Bill.PaidAllocations)) || !reflect.DeepEqual(amounts(before.Bill.OwedAllocations), amounts(after.Bill.OwedAllocations)) {
		t.Fatalf("allocations changed: %+v -> %+v", before.Bill, after.Bill)
	}
	if after.Bill.ContractVersion != contract4splitus.BillContractVersion || after.Bill.BillKind != contract4splitus.BillKindGeneral || after.Bill.Posting.OperationKey != before.Bill.Posting.OperationKey || after.Bill.UpdatedAt < after.Bill.CreatedAt {
		t.Fatalf("bill = %+v", after.Bill)
	}
}

func TestDebtusStatusV1SummarizesSettlement(t *testing.T) {
	t.Parallel()
	type status = contract4debtus.SettlementStatus
	const settled, unsettled, partly = contract4debtus.SettlementStatusSettled, contract4debtus.SettlementStatusUnsettled, status(contract4splitus.DebtusSettlementStatusPartSettled)
	bill := models4splitus.Bill{SpaceID: billSpaceID, BillID: billID1, Currency: "EUR"}
	for name, tc := range map[string]struct {
		lines []status
		want  contract4splitus.DebtusSettlementStatus
	}{
		"nothing to settle": {nil, contract4splitus.DebtusSettlementStatusSettled},
		"all settled":       {[]status{settled, settled}, contract4splitus.DebtusSettlementStatusSettled},
		"none settled":      {[]status{unsettled, unsettled}, contract4splitus.DebtusSettlementStatusUnsettled},
		"one of two":        {[]status{settled, unsettled}, contract4splitus.DebtusSettlementStatusPartSettled},
		"one in part":       {[]status{partly, unsettled}, contract4splitus.DebtusSettlementStatusPartSettled},
		"unknown status":    {[]status{"lost"}, ""},
	} {
		source := contract4debtus.SourceRef{Namespace: contract4debtus.SourceNamespaceSplitus, SpaceID: billSpaceID, RecordID: billID1}
		current := contract4debtus.SourceObligationsStatus{PostingStatus: contract4debtus.PostingStatusApplied, LatestReceipt: contract4debtus.SourceObligationsReceipt{ReceiptID: "receipt", Source: source, Revision: 1}}
		var revision models4splitus.AllocationRevision
		for i, lineStatus := range tc.lines {
			lineID, ids := []string{"line-0", "line-1"}[i], []string{[]string{"debt-0", "debt-1"}[i]}
			debtor, creditor := contract4debtus.ContactRef{SpaceID: billSpaceID, ContactID: lineID}, contract4debtus.ContactRef{SpaceID: billSpaceID, ContactID: "payer"}
			revision.DesiredLines = append(revision.DesiredLines, contract4debtus.ObligationLine{LineID: lineID, Debtor: debtor, Creditor: creditor, Currency: "EUR", AmountMinor: 10})
			current.LatestReceipt.Obligations = append(current.LatestReceipt.Obligations, contract4debtus.ObligationResult{LineID: lineID, ObligationIDs: ids})
			current.Obligations = append(current.Obligations, contract4debtus.SourceObligationStatus{LineID: lineID, ObligationIDs: ids, Debtor: debtor, Creditor: creditor, Currency: "EUR", PrincipalMinor: 10, Status: lineStatus})
		}
		got, err := debtusStatusV1(bill, revision, models4splitus.PostingIntent{AppliedReceipt: receiptToStored(current.LatestReceipt)}, current)
		if got.Status != tc.want || (err != nil) != (tc.want == "") {
			t.Errorf("%s: status = %q, err = %v, want %q", name, got.Status, err, tc.want)
		}
	}
}

func TestSameStringsAsSet(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		a, b []string
		want bool
	}{
		{[]string{"x", "y"}, []string{"y", "x"}, true},
		{[]string{"x"}, []string{"x", "y"}, false},
		{[]string{"x", "x"}, []string{"x", "x"}, false},
		{[]string{"x", "y"}, []string{"x", "z"}, false},
	} {
		if got := sameStringsAsSet(tc.a, tc.b); got != tc.want {
			t.Errorf("sameStringsAsSet(%v, %v) = %v", tc.a, tc.b, got)
		}
	}
}

func TestReadingBillsOfARemovedMemberIsDenied(t *testing.T) {
	t.Parallel()
	db, debtus := postedBill(t, electricityBill())
	changeStored(t, db, dbo4spaceus.NewSpaceKey(billSpaceID), func(space *dbo4spaceus.SpaceDbo) { space.UserIDs = []string{ownerID} })
	if _, err := newBillProvider(t, db, debtus).GetBill(asUser(flatmateID), flatmateID, getBillRequest()); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("removed member error = %v", err)
	}
}
