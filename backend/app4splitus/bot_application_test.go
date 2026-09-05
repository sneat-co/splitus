package app4splitus

import (
	"context"
	"testing"

	"github.com/sneat-co/sneat-ext-contracts/debtus/contract4debtus"
	"github.com/sneat-co/splitus/backend/models4splitus"
)

type testBotStore struct {
	bills       map[models4splitus.BillRef]models4splitus.BotBillReadModel
	legacy      map[string]models4splitus.BillRef
	spaces      map[string]models4splitus.BotSpaceSummary
	settlements []models4splitus.BotSettlementReadModel
	chat        models4splitus.BotChatBinding
}

func newTestBotStore() *testBotStore {
	return &testBotStore{bills: map[models4splitus.BillRef]models4splitus.BotBillReadModel{}, legacy: map[string]models4splitus.BillRef{}, spaces: map[string]models4splitus.BotSpaceSummary{}}
}

func (s *testBotStore) Create(_ context.Context, _, _ string, bill models4splitus.BotBillReadModel) (models4splitus.BotBillReadModel, error) {
	if existing, ok := s.bills[bill.Ref]; ok {
		return existing, nil
	}
	s.bills[bill.Ref] = bill
	s.legacy[bill.Ref.BillID] = bill.Ref
	return bill, nil
}

func (s *testBotStore) Read(_ context.Context, ref models4splitus.BillRef) (models4splitus.BotBillReadModel, error) {
	bill, ok := s.bills[ref]
	if !ok {
		return models4splitus.BotBillReadModel{}, ErrBotBillNotFound
	}
	return bill, nil
}

func (s *testBotStore) Update(_ context.Context, _, _ string, ref models4splitus.BillRef, update func(*models4splitus.BotBillReadModel) error) (models4splitus.BotBillReadModel, error) {
	bill, ok := s.bills[ref]
	if !ok {
		return models4splitus.BotBillReadModel{}, ErrBotBillNotFound
	}
	if err := update(&bill); err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	s.bills[ref] = bill
	return bill, nil
}

func (s *testBotStore) ResolveLegacyBill(_ context.Context, billID string) (models4splitus.BillRef, error) {
	ref, ok := s.legacy[billID]
	if !ok {
		return models4splitus.BillRef{}, ErrBotBillNotFound
	}
	return ref, nil
}

func (s *testBotStore) ListOutstandingForUser(_ context.Context, spaceID, userID string) ([]models4splitus.BotBillSummary, error) {
	var result []models4splitus.BotBillSummary
	for _, bill := range s.bills {
		if bill.Ref.SpaceID != spaceID || bill.Status != models4splitus.BotBillStatusOutstanding {
			continue
		}
		for _, member := range bill.Members {
			if member.UserID == userID {
				result = append(result, models4splitus.BotBillSummary{Ref: bill.Ref, Title: bill.Title, Currency: bill.Currency, TotalMinor: bill.TotalMinor, Status: bill.Status})
			}
		}
	}
	return result, nil
}

func (s *testBotStore) ListBillsForSpace(_ context.Context, spaceID string) ([]models4splitus.BotBillSummary, error) {
	var result []models4splitus.BotBillSummary
	for _, bill := range s.bills {
		if bill.Ref.SpaceID == spaceID {
			result = append(result, models4splitus.BotBillSummary{Ref: bill.Ref, Title: bill.Title, Currency: bill.Currency, TotalMinor: bill.TotalMinor, Status: bill.Status})
		}
	}
	return result, nil
}

func (s *testBotStore) ReadGroup(_ context.Context, spaceID string) (models4splitus.BotGroupReadModel, error) {
	space := s.spaces[spaceID]
	space.SpaceID = spaceID
	return models4splitus.BotGroupReadModel{Space: space, Chat: s.chat}, nil
}

func (s *testBotStore) ReadUserSummary(_ context.Context, spaceID, userID string) (models4splitus.BotUserSummary, error) {
	outstanding, err := s.ListOutstandingForUser(context.Background(), spaceID, userID)
	return models4splitus.BotUserSummary{UserID: userID, Outstanding: outstanding}, err
}

func (s *testBotStore) UpdateSpace(_ context.Context, _, _ string, spaceID string, update func(*models4splitus.BotSpaceSummary) error) (models4splitus.BotSpaceSummary, error) {
	space := s.spaces[spaceID]
	space.SpaceID = spaceID
	if err := update(&space); err != nil {
		return models4splitus.BotSpaceSummary{}, err
	}
	s.spaces[spaceID] = space
	return space, nil
}

func (s *testBotStore) SaveSettlement(_ context.Context, _, _ string, settlement models4splitus.BotSettlementReadModel) (models4splitus.BotSettlementReadModel, error) {
	s.settlements = append(s.settlements, settlement)
	return settlement, nil
}

func (s *testBotStore) ListSettlements(_ context.Context, spaceID, _ string) ([]models4splitus.BotSettlementReadModel, error) {
	var result []models4splitus.BotSettlementReadModel
	for _, settlement := range s.settlements {
		if settlement.SpaceID == spaceID {
			result = append(result, settlement)
		}
	}
	return result, nil
}

func (s *testBotStore) SearchInline(_ context.Context, _ string, spaceID string, _ string, limit int) ([]models4splitus.BotBillSummary, error) {
	result := make([]models4splitus.BotBillSummary, 0, limit)
	for _, bill := range s.bills {
		if bill.Ref.SpaceID != spaceID {
			continue
		}
		result = append(result, models4splitus.BotBillSummary{Ref: bill.Ref, Title: bill.Title, Currency: bill.Currency, TotalMinor: bill.TotalMinor, Status: bill.Status})
		if len(result) == limit {
			break
		}
	}
	return result, nil
}

func (s *testBotStore) BindChat(_ context.Context, _ string, binding models4splitus.BotChatBinding) (models4splitus.BotChatBinding, error) {
	s.chat = binding
	return binding, nil
}

type testPoster struct{}

type testBotAuthorizer struct{}

func (testBotAuthorizer) AuthorizeBotAccess(context.Context, BotAuthorizationRequest) error {
	return nil
}

func (testPoster) PostFinalizedBill(_ context.Context, operationID, _ string, bill models4splitus.BotBillReadModel) (BotPostingResult, error) {
	return BotPostingResult{
		Status:        contract4debtus.PostingStatusApplied,
		DebtusSource:  contract4debtus.SourceRef{Namespace: contract4debtus.SourceNamespaceSplitus, SpaceID: bill.Ref.SpaceID, RecordID: bill.Ref.BillID},
		DebtusBillIDs: []string{"debtus-" + operationID}, ReturnChain: []string{"return-1"},
	}, nil
}

type testSettlementAuthority struct{}

func (testSettlementAuthority) Settle(_ context.Context, cmd SettleCommand) (models4splitus.BotSettlementReadModel, error) {
	return models4splitus.BotSettlementReadModel{SettlementID: "settlement-" + cmd.OperationID, SpaceID: cmd.SpaceID, FromMemberID: cmd.FromMemberID, ToMemberID: cmd.ToMemberID, Currency: cmd.Currency, AmountMinor: cmd.AmountMinor, BillIDs: append([]string(nil), cmd.BillIDs...)}, nil
}

type testLegacySplitProjection struct{}

type testLegacySplitMemberResolver struct{}

func (testLegacySplitMemberResolver) ResolveLegacySplitMembers(_ context.Context, _ string, _ string, contactIDs []string) (string, map[string]string, error) {
	names := make(map[string]string, len(contactIDs))
	for _, id := range contactIDs {
		names[id] = "Contact " + id
	}
	return "Payer", names, nil
}

func (testLegacySplitProjection) PostedTransfers(_ context.Context, _ string, bill models4splitus.BotBillReadModel) ([]LegacySplitTransfer, error) {
	return []LegacySplitTransfer{{ID: bill.DebtusBillIDs[0], ContactID: bill.Members[1].ContactID, AmountMinor: bill.Members[1].OwesMinor}}, nil
}

func (testLegacySplitProjection) ProjectSplit(_ context.Context, _ string, bill models4splitus.BotBillReadModel) (LegacySplitReadModel, error) {
	return LegacySplitReadModel{ID: bill.Ref.BillID, Title: bill.Title, Currency: bill.Currency, AmountMinor: bill.TotalMinor, Status: string(bill.Status)}, nil
}

func TestBotLifecyclePreservesCallbackAndMutationSemantics(t *testing.T) {
	ctx := context.Background()
	store := newTestBotStore()
	gateStore := &testCutoverStore{state: CutoverState{Mode: CutoverModeSplitus, Revision: 1}}
	gate, err := NewCoordinatedWriterGate(gateStore)
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewBotService(store, gate, testBotAuthorizer{}, testPoster{}, testSettlementAuthority{})
	if err != nil {
		t.Fatal(err)
	}
	bill, err := service.CreateDraft(ctx, CreateDraftCommand{OperationID: "create-1", SpaceID: "space-1", BillID: "bill-1", ActorUserID: "user-1", Title: "Power", TotalMinor: 9000, ActorPaidMinor: 9000, TelegramMessageID: "message-1"})
	if err != nil {
		t.Fatal(err)
	}
	title := "Electricity"
	bill, err = service.EditBill(ctx, EditBillCommand{OperationID: "edit-1", Ref: bill.Ref, ActorUserID: "user-1", ExpectedRevision: bill.Revision, Title: &title})
	if err != nil {
		t.Fatal(err)
	}
	bill, joined, err := service.JoinBill(ctx, JoinBillCommand{OperationID: "join-1", Ref: bill.Ref, ActorUserID: "user-2", ExpectedRevision: bill.Revision, Member: models4splitus.BotBillMember{MemberID: "user-2", UserID: "user-2", Name: "Two", OwesMinor: 4500}})
	if err != nil || !joined {
		t.Fatalf("join: joined=%v err=%v", joined, err)
	}
	bill, err = service.AddParticipants(ctx, AddParticipantsCommand{OperationID: "participants-1", Ref: bill.Ref, ActorUserID: "user-1", ExpectedRevision: bill.Revision, Members: []models4splitus.BotBillMember{{MemberID: "contact-3", ContactID: "contact-3", Name: "Three", OwesMinor: 4500}}})
	if err != nil {
		t.Fatal(err)
	}
	bill, err = service.ChangeCurrency(ctx, ChangeCurrencyCommand{OperationID: "currency-1", Ref: bill.Ref, ActorUserID: "user-1", ExpectedRevision: bill.Revision, Currency: "EUR"})
	if err != nil {
		t.Fatal(err)
	}
	bill, err = service.ChangeShares(ctx, ChangeSharesCommand{OperationID: "shares-1", Ref: bill.Ref, ActorUserID: "user-1", ExpectedRevision: bill.Revision, MemberID: "user-2", Delta: 2})
	if err != nil {
		t.Fatal(err)
	}
	bill, err = service.ChangeSplitMode(ctx, ChangeSplitModeCommand{OperationID: "mode-1", Ref: bill.Ref, ActorUserID: "user-1", ExpectedRevision: bill.Revision, Mode: models4splitus.BotSplitModeEqually})
	if err != nil {
		t.Fatal(err)
	}
	bill, err = service.FinalizeBill(ctx, FinalizeBillCommand{OperationID: "finalize-1", Ref: bill.Ref, ActorUserID: "user-1", ExpectedRevision: bill.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if bill.Status != models4splitus.BotBillStatusOutstanding {
		t.Fatalf("status = %q", bill.Status)
	}
	bill, err = service.PostFinalizedBill(ctx, PostFinalizedBillCommand{OperationID: "post-1", Ref: bill.Ref, ActorUserID: "user-1", ExpectedRevision: bill.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if bill.PostingStatus != contract4debtus.PostingStatusApplied || bill.DebtusSource == nil || len(bill.ReturnChain) != 1 {
		t.Fatalf("posting result = %+v", bill)
	}
	bill, err = service.AssignGroup(ctx, AssignGroupCommand{OperationID: "group-1", Ref: bill.Ref, ActorUserID: "user-1", ExpectedRevision: bill.Revision, GroupID: "space-1"})
	if err != nil {
		t.Fatal(err)
	}
	ref, err := service.ResolveLegacyBill(ctx, "user-1", "bill-1")
	if err != nil || ref != bill.Ref {
		t.Fatalf("legacy callback ref = %+v, err = %v", ref, err)
	}
	bill, err = service.DeleteBill(ctx, BillStatusCommand{OperationID: "delete-1", Ref: bill.Ref, ActorUserID: "user-1", ExpectedRevision: bill.Revision})
	if err != nil || bill.Status != models4splitus.BotBillStatusDeleted {
		t.Fatalf("delete bill = %+v, err = %v", bill, err)
	}
	bill, err = service.RestoreBill(ctx, BillStatusCommand{OperationID: "restore-1", Ref: bill.Ref, ActorUserID: "user-1", ExpectedRevision: bill.Revision})
	if err != nil || bill.Status != models4splitus.BotBillStatusOutstanding {
		t.Fatalf("restore bill = %+v, err = %v", bill, err)
	}
	binding, err := service.BindChat(ctx, BindChatCommand{OperationID: "chat-1", ActorUserID: "user-1", Binding: models4splitus.BotChatBinding{SpaceID: "space-1", ChatID: 42, Title: "House"}})
	if err != nil || binding.ChatID != 42 {
		t.Fatalf("chat binding = %+v, err = %v", binding, err)
	}
	space, added, err := service.UpsertSpaceMembers(ctx, UpsertSpaceMembersCommand{OperationID: "space-members-1", ActorUserID: "user-1", SpaceID: "space-1", Members: []models4splitus.BotBillMember{{MemberID: "user-2", UserID: "user-2", Name: "Two"}}})
	if err != nil || len(added) != 1 || len(space.Members) != 1 {
		t.Fatalf("space members = %+v, added = %+v, err = %v", space, added, err)
	}
	space, err = service.SetSpaceSettings(ctx, SetSpaceSettingsCommand{OperationID: "space-settings-1", ActorUserID: "user-1", SpaceID: "space-1", PrimaryCurrency: "EUR", SplitMode: models4splitus.BotSplitModeEqually})
	if err != nil || space.PrimaryCurrency != "EUR" {
		t.Fatalf("space settings = %+v, err = %v", space, err)
	}
	settlement, err := service.Settle(ctx, SettleCommand{OperationID: "settle-1", ActorUserID: "user-1", SpaceID: "space-1", FromMemberID: "user-2", ToMemberID: "user-1", Currency: "EUR", AmountMinor: 4500, BillIDs: []string{"bill-1"}})
	if err != nil || settlement.SettlementID != "settlement-settle-1" {
		t.Fatalf("settlement = %+v, err = %v", settlement, err)
	}
	results, err := service.SearchInline(ctx, "user-1", "space-1", "electric", 10)
	if err != nil || len(results) != 1 {
		t.Fatalf("inline results = %v, err = %v", results, err)
	}
	if bill.Title != "Electricity" || bill.Currency != "EUR" || len(bill.Members) != 3 || bill.GroupID != "space-1" {
		t.Fatalf("final bill = %+v", bill)
	}
}

func TestCompatibilityForwarderUsesBotLifecycleForLegacyCreateSplit(t *testing.T) {
	ctx := context.Background()
	store := newTestBotStore()
	gateStore := &testCutoverStore{state: CutoverState{Mode: CutoverModeSplitus, Revision: 1}}
	gate, err := NewCoordinatedWriterGate(gateStore)
	if err != nil {
		t.Fatal(err)
	}
	bots, err := NewBotService(store, gate, testBotAuthorizer{}, testPoster{}, testSettlementAuthority{})
	if err != nil {
		t.Fatal(err)
	}
	forwarder, err := NewCompatibilityForwarder(bots, testLegacySplitProjection{}, testLegacySplitMemberResolver{})
	if err != nil {
		t.Fatal(err)
	}
	response, err := forwarder.CreateLegacySplit(ctx, "user-1", LegacyCreateSplitRequest{OperationID: "split-operation-1", SpaceID: "space-1", BillID: "legacy-bill-1", Title: "Water", Currency: "EUR", Amount: "10.00", SplitMode: models4splitus.BotSplitModeEqually, ParticipantContactIDs: []string{"contact-2"}})
	if err != nil {
		t.Fatal(err)
	}
	bill := store.bills[models4splitus.BillRef{SpaceID: "space-1", BillID: "legacy-bill-1"}]
	if response.ID != "legacy-bill-1" || len(response.Transfers) != 1 || bill.Status != models4splitus.BotBillStatusOutstanding || bill.PostingStatus != contract4debtus.PostingStatusApplied || len(bill.Members) != 2 || bill.Members[0].PaidMinor != 1000 || bill.Members[0].OwesMinor != 500 || bill.Members[1].OwesMinor != 500 {
		t.Fatalf("legacy split did not use the authoritative lifecycle: response=%+v bill=%+v", response, bill)
	}
}

func TestLegacyPercentageSplitUsesLargestRemainder(t *testing.T) {
	members, err := legacySplitMembers("user-1", 100, models4splitus.BotSplitModePercentage, []string{"contact-2", "contact-3"}, []LegacySplitShare{
		{ContactID: "", Percent: "33.33"},
		{ContactID: "contact-2", Percent: "33.33"},
		{ContactID: "contact-3", Percent: "33.34"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if members[0].AmountMinor != 33 || members[1].AmountMinor != 33 || members[2].AmountMinor != 34 {
		t.Fatalf("percentage allocation = %+v", members)
	}
}
