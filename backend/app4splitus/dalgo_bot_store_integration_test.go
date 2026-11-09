package app4splitus

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/sneat-core-modules/spaceus/dbo4spaceus"
	"github.com/sneat-co/sneat-ext-contracts/debtus/contract4debtus"
	"github.com/sneat-co/sneat-ext-contracts/splitus/contract4splitus"
	"github.com/sneat-co/sneat-go-core/coretypes"
	"github.com/sneat-co/sneat-go-core/facade"
	"github.com/sneat-co/sneat-go-core/models/dbmodels"
	"github.com/sneat-co/splitus/backend/dal4splitus"
	"github.com/sneat-co/splitus/backend/models4splitus"
)

func TestDalgoBotJourneyPromotesIntoCanonicalWebBill(t *testing.T) {
	baseCtx, db := newTestDALgoDB(t)
	spaceID := fmt.Sprintf("splitusbot%d", time.Now().UnixNano())
	creatorID, postingActorID, billID := "alex-user", "bob-user", "electricity-1"
	t.Cleanup(func() { deleteSplitusTestSpace(t, db, spaceID) })
	space := dbo4spaceus.NewSpaceEntry(coretypes.SpaceID(spaceID))
	space.Data.Type, space.Data.Status, space.Data.Title = coretypes.SpaceTypeGroup, dbmodels.StatusActive, "Housemates"
	space.Data.UserIDs, space.Data.Modules = []string{creatorID, postingActorID}, []string{splitusCapability}
	space.Data.CreatedAt, space.Data.UpdatedAt = time.Now().UTC(), time.Now().UTC()
	space.Data.CreatedBy, space.Data.UpdatedBy, space.Data.Version = creatorID, creatorID, 1
	if err := db.RunReadwriteTransaction(baseCtx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Insert(ctx, space.Record)
	}); err != nil {
		t.Fatal(err)
	}
	debtus := &canonicalPosterDebtusProvider{}
	canonical, err := NewService(db, exactAuthorizer{spaceID: spaceID, userID: postingActorID}, debtus)
	if err != nil {
		t.Fatal(err)
	}
	provider, err := NewBillProviderV1(canonical, testBillProviderAuthority{}, fixedActorContactResolver("alex-contact"))
	if err != nil {
		t.Fatal(err)
	}
	poster, err := NewBillProviderFinalizedBillPoster(provider, fixedBotMemberContactResolver{})
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewDalgoBotBillStore(db)
	if err != nil {
		t.Fatal(err)
	}
	bot, err := NewActiveBotService(store, testBotAuthorizer{}, poster, testSettlementAuthority{})
	if err != nil {
		t.Fatal(err)
	}
	creatorCtx := facade.NewContextWithUserID(baseCtx, creatorID)
	createCommand := CreateDraftCommand{OperationID: "create-electricity", SpaceID: spaceID, BillID: billID, ActorUserID: creatorID, Title: "Electricity", Currency: "EUR", TotalMinor: 100, ActorPaidMinor: 100, ActorShares: 1}
	draft, err := bot.CreateDraft(creatorCtx, createCommand)
	if err != nil || draft.Revision != 1 {
		t.Fatalf("create draft = %+v, err=%v", draft, err)
	}
	replayedDraft, err := bot.CreateDraft(creatorCtx, createCommand)
	if err != nil || !replayedDraft.CreatedAt.Equal(draft.CreatedAt) || replayedDraft.Revision != draft.Revision {
		t.Fatalf("lost-response create replay = %+v, err=%v", replayedDraft, err)
	}
	changedCreate := createCommand
	changedCreate.Title = "Changed electricity"
	if _, err = bot.CreateDraft(creatorCtx, changedCreate); !errors.Is(err, ErrOperationConflict) {
		t.Fatalf("changed create replay = %v", err)
	}
	draft, err = bot.AddParticipants(creatorCtx, AddParticipantsCommand{OperationID: "add-bob", Ref: draft.Ref, ActorUserID: creatorID, ExpectedRevision: draft.Revision, Members: []models4splitus.BotBillMember{{MemberID: "bob", UserID: postingActorID, ContactID: "bob-contact", Name: "Bob", Shares: 2}}})
	if err != nil || draft.Revision != 2 {
		t.Fatalf("add participant = %+v, err=%v", draft, err)
	}
	draft, err = bot.ChangeSplitMode(creatorCtx, ChangeSplitModeCommand{OperationID: "split-shares", Ref: draft.Ref, ActorUserID: creatorID, ExpectedRevision: draft.Revision, Mode: models4splitus.BotSplitModeShares})
	if err != nil || draft.Revision != 3 {
		t.Fatalf("change shares = %+v, err=%v", draft, err)
	}
	finalized, err := bot.FinalizeBill(creatorCtx, FinalizeBillCommand{OperationID: "finalize-electricity", Ref: draft.Ref, ActorUserID: creatorID, ExpectedRevision: draft.Revision})
	if err != nil || finalized.Revision != 4 || finalized.Status != models4splitus.BotBillStatusOutstanding {
		t.Fatalf("finalize = %+v, err=%v", finalized, err)
	}
	postingCtx := facade.NewContextWithUserID(baseCtx, postingActorID)
	postCommand := PostFinalizedBillCommand{OperationID: "post-electricity", Ref: finalized.Ref, ActorUserID: postingActorID, ExpectedRevision: finalized.Revision}
	posted, err := bot.PostFinalizedBill(postingCtx, postCommand)
	if err != nil || posted.Revision != 5 || posted.PostingStatus != contract4debtus.PostingStatusApplied {
		t.Fatalf("post = %+v, err=%v", posted, err)
	}
	replayed, err := bot.PostFinalizedBill(postingCtx, postCommand)
	if err != nil || replayed.Revision != posted.Revision || replayed.PostingStatus != posted.PostingStatus {
		t.Fatalf("lost-response replay = %+v, err=%v", replayed, err)
	}
	changedReplay := postCommand
	changedReplay.ExpectedRevision--
	if _, err = bot.PostFinalizedBill(postingCtx, changedReplay); !errors.Is(err, ErrOperationConflict) {
		t.Fatalf("changed operation replay = %v", err)
	}

	var stored models4splitus.Bill
	if err = db.Get(postingCtx, record.NewRecordWithData(dal4splitus.BillKey(spaceID, billID), &stored)); err != nil {
		t.Fatal(err)
	}
	if stored.SpaceID != spaceID || stored.BillID != billID || stored.TotalMinor != 100 || stored.PostingStatus != contract4debtus.PostingStatusApplied {
		t.Fatalf("canonical web bill = %+v", stored)
	}
	owed := map[string]int64{}
	for _, allocation := range stored.OwedAllocations {
		owed[allocation.ContactID] = allocation.AmountMinor
	}
	if owed["alex-contact"] != 34 || owed["bob-contact"] != 66 {
		t.Fatalf("canonical weighted allocations = %+v", owed)
	}
	web, err := provider.GetBill(postingCtx, postingActorID, contract4splitus.GetBillV1Request{ContractVersion: contract4splitus.BillContractVersion, SpaceID: spaceID, BillID: billID})
	if err != nil || web.Bill.Title == nil || *web.Bill.Title != "Electricity" || web.Bill.RecorderUserID != postingActorID || web.Bill.Posting.Status != contract4splitus.PostingStatusApplied || web.Bill.Debtus == nil {
		t.Fatalf("web provider bill = %+v, err=%v", web, err)
	}
	details, nextCursor, err := provider.ListBillDetails(postingCtx, postingActorID, contract4splitus.ListBillsV1Request{ContractVersion: contract4splitus.BillContractVersion, SpaceID: spaceID, PageSize: 10})
	if err != nil || nextCursor != nil || len(details) != 1 || details[0].BillID != billID || details[0].Debtus == nil || len(details[0].OwedAllocations) != 2 {
		t.Fatalf("full bill details = %+v, cursor=%v, err=%v", details, nextCursor, err)
	}
	listed, err := bot.ListOutstandingForUser(postingCtx, postingActorID, spaceID, postingActorID)
	if err != nil || len(listed) != 1 || listed[0].Ref != posted.Ref {
		t.Fatalf("bot outstanding = %+v, err=%v", listed, err)
	}
	resolved, err := bot.ResolveLegacyBill(postingCtx, postingActorID, billID)
	if err != nil || resolved != posted.Ref {
		t.Fatalf("legacy callback resolution = %+v, err=%v", resolved, err)
	}
}

type testBillProviderAuthority struct{}

func (testBillProviderAuthority) PrepareSaveBill(context.Context, dal.DB, string, string, string) (Authorization, error) {
	return Authorization{}, nil
}

func (testBillProviderAuthority) PrepareReadBills(context.Context, dal.DB, string, string, string, string) (Authorization, error) {
	return Authorization{}, nil
}

func (testBillProviderAuthority) PreparePostBill(context.Context, dal.DB, string, string, string) (Authorization, error) {
	return Authorization{}, nil
}

type fixedActorContactResolver string

func (r fixedActorContactResolver) ResolveActorContactID(context.Context, string, string) (string, error) {
	return string(r), nil
}

type fixedBotMemberContactResolver struct{}

func (fixedBotMemberContactResolver) ResolveBotMemberContactID(_ context.Context, _ string, member models4splitus.BotBillMember) (string, error) {
	if member.ContactID != "" {
		return member.ContactID, nil
	}
	if member.UserID == "alex-user" {
		return "alex-contact", nil
	}
	return "", errors.New("no Contactus contact")
}

type canonicalPosterDebtusProvider struct {
	mu      sync.Mutex
	request contract4debtus.ReconcileSourceObligationsRequest
	receipt contract4debtus.SourceObligationsReceipt
}

func (p *canonicalPosterDebtusProvider) ReconcileSourceObligations(_ context.Context, request contract4debtus.ReconcileSourceObligationsRequest) (contract4debtus.ReconcileSourceObligationsResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.receipt.ReceiptID != "" {
		return contract4debtus.ReconcileSourceObligationsResult{PostingStatus: contract4debtus.PostingStatusApplied, AppliedReceipt: &p.receipt}, nil
	}
	obligations := make([]contract4debtus.ObligationResult, len(request.DesiredLines))
	for i, line := range request.DesiredLines {
		obligations[i] = contract4debtus.ObligationResult{LineID: line.LineID, ObligationIDs: []string{"debtus-" + line.LineID}}
	}
	p.request = request
	p.receipt = contract4debtus.SourceObligationsReceipt{ReceiptID: "bot-poster-receipt", Source: request.Source, Revision: request.NewRevision, OperationKey: request.OperationKey, InputDigest: request.InputDigest, Obligations: obligations}
	return contract4debtus.ReconcileSourceObligationsResult{PostingStatus: contract4debtus.PostingStatusApplied, AppliedReceipt: &p.receipt}, nil
}

func (p *canonicalPosterDebtusProvider) GetSourceObligationsStatus(context.Context, contract4debtus.GetSourceObligationsStatusRequest) (contract4debtus.SourceObligationsStatus, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	statuses := make([]contract4debtus.SourceObligationStatus, len(p.request.DesiredLines))
	for i, line := range p.request.DesiredLines {
		statuses[i] = contract4debtus.SourceObligationStatus{LineID: line.LineID, ObligationIDs: append([]string(nil), p.receipt.Obligations[i].ObligationIDs...), Debtor: line.Debtor, Creditor: line.Creditor, Currency: line.Currency, PrincipalMinor: line.AmountMinor, OutstandingMinor: line.AmountMinor, Status: contract4debtus.SettlementStatusUnsettled}
	}
	return contract4debtus.SourceObligationsStatus{PostingStatus: contract4debtus.PostingStatusApplied, LatestReceipt: p.receipt, Obligations: statuses}, nil
}

func (*canonicalPosterDebtusProvider) ListSourceObligationActivities(context.Context, contract4debtus.ListSourceObligationActivitiesRequest) (contract4debtus.SourceObligationActivitiesPage, error) {
	return contract4debtus.SourceObligationActivitiesPage{}, nil
}

func deleteSplitusTestSpace(t *testing.T, db dal.DB, spaceID string) {
	t.Helper()
	root := dbo4spaceus.NewSpaceModuleKey(coretypes.SpaceID(spaceID), coretypes.ExtID("splitus"))
	for _, collection := range []string{botBillWorkflowsCollection, botSpaceSummariesCollection, botSettlementsCollection, botChatBindingsCollection, botSettlementOpsCollection, models4splitus.BillsCollection, models4splitus.AllocationRevisionsCollection, models4splitus.PostingIntentsCollection} {
		collectionRef := dal.NewCollectionRef(collection, "", root)
		for _, rec := range listDALgoCollection(t, db, collectionRef) {
			deleteDALgoCollection(t, db, dal.NewCollectionRef(botWorkflowOperations, "", rec.Key()))
			deleteDALgoKeys(t, db, rec.Key())
		}
	}
}
