package app4splitus

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
	"github.com/sneat-co/splitus/backend/models4splitus"
)

type recordingBotAuthorizer struct {
	requests []BotAuthorizationRequest
	err      error
}

func (a *recordingBotAuthorizer) AuthorizeBotAccess(_ context.Context, request BotAuthorizationRequest) error {
	a.requests = append(a.requests, request)
	return a.err
}

type closedWriterGate struct{}

func (closedWriterGate) Enter(context.Context, WriterID, string) (WriterLease, error) {
	return nil, ErrWriterDisabled
}

type failingPorts struct{ err error }

func (p failingPorts) PostFinalizedBill(context.Context, string, string, models4splitus.BotBillReadModel) (BotPostingResult, error) {
	return BotPostingResult{}, p.err
}

func (p failingPorts) Settle(context.Context, SettleCommand) (models4splitus.BotSettlementReadModel, error) {
	return models4splitus.BotSettlementReadModel{}, p.err
}

// botIDs are the identities every bot command carries.
type botIDs struct{ operation, actor, space, bill string }

func (ids botIDs) ref() models4splitus.BillRef {
	return models4splitus.BillRef{SpaceID: ids.space, BillID: ids.bill}
}

var validBotIDs = botIDs{operation: "op-1", actor: "user-1", space: "space1", bill: "bill-1"}

type botCall struct {
	action    string // the action the actor must be authorized for
	spaceWide bool   // the command addresses the Space, not one bill
	reads     bool   // the command has no operation ID and needs no writer gate
	call      func(context.Context, *BotService, botIDs) error
}

var secondMember = models4splitus.BotBillMember{MemberID: "user-2", UserID: "user-2", Name: "Two"}

// botCalls has one valid use of every authorized BotApplication command.
func botCalls() []botCall {
	return []botCall{
		{action: "bill.create-draft", call: func(ctx context.Context, s *BotService, ids botIDs) error {
			_, err := s.CreateDraft(ctx, CreateDraftCommand{OperationID: ids.operation, SpaceID: ids.space, BillID: ids.bill, ActorUserID: ids.actor, TotalMinor: 100})
			return err
		}},
		{action: "bill.edit", call: func(ctx context.Context, s *BotService, ids botIDs) error {
			_, err := s.EditBill(ctx, EditBillCommand{OperationID: ids.operation, ActorUserID: ids.actor, Ref: ids.ref(), ExpectedRevision: 1})
			return err
		}},
		{action: "bill.add-participants", call: func(ctx context.Context, s *BotService, ids botIDs) error {
			_, err := s.AddParticipants(ctx, AddParticipantsCommand{OperationID: ids.operation, ActorUserID: ids.actor, Ref: ids.ref(), ExpectedRevision: 1})
			return err
		}},
		{action: "bill.join", call: func(ctx context.Context, s *BotService, ids botIDs) error {
			_, _, err := s.JoinBill(ctx, JoinBillCommand{OperationID: ids.operation, ActorUserID: ids.actor, Ref: ids.ref(), ExpectedRevision: 1, Member: secondMember})
			return err
		}},
		{action: "bill.change-currency", call: func(ctx context.Context, s *BotService, ids botIDs) error {
			_, err := s.ChangeCurrency(ctx, ChangeCurrencyCommand{OperationID: ids.operation, ActorUserID: ids.actor, Ref: ids.ref(), ExpectedRevision: 1, Currency: "EUR"})
			return err
		}},
		{action: "bill.change-shares", call: func(ctx context.Context, s *BotService, ids botIDs) error {
			_, err := s.ChangeShares(ctx, ChangeSharesCommand{OperationID: ids.operation, ActorUserID: ids.actor, Ref: ids.ref(), ExpectedRevision: 1, MemberID: "user-1", Delta: 1})
			return err
		}},
		{action: "bill.change-split-mode", call: func(ctx context.Context, s *BotService, ids botIDs) error {
			_, err := s.ChangeSplitMode(ctx, ChangeSplitModeCommand{OperationID: ids.operation, ActorUserID: ids.actor, Ref: ids.ref(), ExpectedRevision: 1, Mode: models4splitus.BotSplitModeShares})
			return err
		}},
		{action: "bill.finalize", call: func(ctx context.Context, s *BotService, ids botIDs) error {
			_, err := s.FinalizeBill(ctx, FinalizeBillCommand{OperationID: ids.operation, ActorUserID: ids.actor, Ref: ids.ref(), ExpectedRevision: 1})
			return err
		}},
		{action: "bill.post", call: func(ctx context.Context, s *BotService, ids botIDs) error {
			_, err := s.PostFinalizedBill(ctx, PostFinalizedBillCommand{OperationID: ids.operation, ActorUserID: ids.actor, Ref: ids.ref(), ExpectedRevision: 1})
			return err
		}},
		{action: "bill.delete", call: func(ctx context.Context, s *BotService, ids botIDs) error {
			_, err := s.DeleteBill(ctx, BillStatusCommand{OperationID: ids.operation, ActorUserID: ids.actor, Ref: ids.ref(), ExpectedRevision: 1})
			return err
		}},
		{action: "bill.restore", call: func(ctx context.Context, s *BotService, ids botIDs) error {
			_, err := s.RestoreBill(ctx, BillStatusCommand{OperationID: ids.operation, ActorUserID: ids.actor, Ref: ids.ref(), ExpectedRevision: 1})
			return err
		}},
		{action: "bill.assign-group", call: func(ctx context.Context, s *BotService, ids botIDs) error {
			_, err := s.AssignGroup(ctx, AssignGroupCommand{OperationID: ids.operation, ActorUserID: ids.actor, Ref: ids.ref(), ExpectedRevision: 1, GroupID: "group-1"})
			return err
		}},
		{action: "space.members.upsert", spaceWide: true, call: func(ctx context.Context, s *BotService, ids botIDs) error {
			_, _, err := s.UpsertSpaceMembers(ctx, UpsertSpaceMembersCommand{OperationID: ids.operation, ActorUserID: ids.actor, SpaceID: ids.space, Members: []models4splitus.BotBillMember{secondMember}})
			return err
		}},
		{action: "space.settings.update", spaceWide: true, call: func(ctx context.Context, s *BotService, ids botIDs) error {
			_, err := s.SetSpaceSettings(ctx, SetSpaceSettingsCommand{OperationID: ids.operation, ActorUserID: ids.actor, SpaceID: ids.space, PrimaryCurrency: "EUR", SplitMode: models4splitus.BotSplitModeEqually})
			return err
		}},
		{action: "settlement.create", spaceWide: true, call: func(ctx context.Context, s *BotService, ids botIDs) error {
			_, err := s.Settle(ctx, SettleCommand{OperationID: ids.operation, ActorUserID: ids.actor, SpaceID: ids.space, FromMemberID: "user-1", ToMemberID: "user-2", Currency: "EUR", AmountMinor: 10})
			return err
		}},
		{action: "chat.bind", spaceWide: true, call: func(ctx context.Context, s *BotService, ids botIDs) error {
			_, err := s.BindChat(ctx, BindChatCommand{OperationID: ids.operation, ActorUserID: ids.actor, Binding: models4splitus.BotChatBinding{SpaceID: ids.space, ChatID: 42}})
			return err
		}},
		{action: "bill.read", reads: true, call: func(ctx context.Context, s *BotService, ids botIDs) error {
			_, err := s.ReadBill(ctx, ids.actor, ids.ref())
			return err
		}},
		{action: "bill.list", reads: true, spaceWide: true, call: func(ctx context.Context, s *BotService, ids botIDs) error {
			_, err := s.ListOutstandingForUser(ctx, ids.actor, ids.space, "user-1")
			return err
		}},
		{action: "bill.list", reads: true, spaceWide: true, call: func(ctx context.Context, s *BotService, ids botIDs) error {
			_, err := s.ListBillsForSpace(ctx, ids.actor, ids.space)
			return err
		}},
		{action: "group.read", reads: true, spaceWide: true, call: func(ctx context.Context, s *BotService, ids botIDs) error {
			_, err := s.ReadGroup(ctx, ids.actor, ids.space)
			return err
		}},
		{action: "user-summary.read", reads: true, spaceWide: true, call: func(ctx context.Context, s *BotService, ids botIDs) error {
			_, err := s.ReadUserSummary(ctx, ids.actor, ids.space, "user-1")
			return err
		}},
		{action: "settlement.list", reads: true, spaceWide: true, call: func(ctx context.Context, s *BotService, ids botIDs) error {
			_, err := s.ListSettlements(ctx, ids.space, ids.actor)
			return err
		}},
		{action: "inline.search", reads: true, spaceWide: true, call: func(ctx context.Context, s *BotService, ids botIDs) error {
			_, err := s.SearchInline(ctx, ids.actor, ids.space, "", 10)
			return err
		}},
	}
}

func TestNewBotServiceRequiresEveryPort(t *testing.T) {
	t.Parallel()
	store, gate, authorizer, poster, settlements := newTestBotStore(), activeWriterGate{}, testBotAuthorizer{}, testPoster{}, testSettlementAuthority{}
	for name, build := range map[string]func() (*BotService, error){
		"bot store":            func() (*BotService, error) { return newBotService(nil, gate, authorizer, poster, settlements) },
		"writer gate":          func() (*BotService, error) { return newBotService(store, nil, authorizer, poster, settlements) },
		"bot authorizer":       func() (*BotService, error) { return newBotService(store, gate, nil, poster, settlements) },
		"poster":               func() (*BotService, error) { return newBotService(store, gate, authorizer, nil, settlements) },
		"settlement authority": func() (*BotService, error) { return newBotService(store, gate, authorizer, poster, nil) },
	} {
		service, err := build()
		if service != nil {
			t.Errorf("service without %s was created", name)
		}
		requireErrorContains(t, err, name)
	}
}

func TestEveryBotCommandIsAuthorizedAndGated(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	denied := errors.New("not a member")
	for _, command := range botCalls() {
		t.Run(command.action, func(t *testing.T) {
			db := sneatcoretesting.NewInMemoryTestDB()
			store := &DalgoBotBillStore{db: &faultDB{DB: db, failAt: 1}, now: storageNow} // any storage call would be reported as errInjected
			authorizer := &recordingBotAuthorizer{err: denied}
			service, err := newBotService(store, activeWriterGate{}, authorizer, failingPorts{}, failingPorts{})
			if err != nil {
				t.Fatal(err)
			}
			err = command.call(ctx, service, validBotIDs)
			if !errors.Is(err, ErrUnauthorized) {
				t.Fatalf("denied command error = %v", err)
			}
			requireErrorContains(t, err, denied.Error())
			want := BotAuthorizationRequest{ActorUserID: validBotIDs.actor, Action: command.action, Ref: validBotIDs.ref()}
			if command.spaceWide {
				want.Ref.BillID = ""
			}
			if !slices.Equal(authorizer.requests, []BotAuthorizationRequest{want}) {
				t.Fatalf("authorization requests = %+v, want %+v", authorizer.requests, want)
			}

			authorizer.err, authorizer.requests = nil, nil
			service.gate = closedWriterGate{}
			if err = command.call(ctx, service, validBotIDs); !command.reads && command.action != "bill.post" && !errors.Is(err, ErrWriterDisabled) {
				t.Fatalf("closed writer gate error = %v", err)
			} else if (command.reads || command.action == "bill.post") && !errors.Is(err, errInjected) {
				t.Fatalf("storage error = %v", err)
			}

			authorizer.requests = nil
			for name, corrupt := range map[string]func(*botIDs){
				"operationID": func(ids *botIDs) { ids.operation = "" },
				"actorUserID": func(ids *botIDs) { ids.actor = "" },
				"spaceID":     func(ids *botIDs) { ids.space = "space/1" },
				"billID":      func(ids *botIDs) { ids.bill = "bill/1" },
			} {
				if name == "operationID" && command.reads || name == "billID" && command.spaceWide {
					continue
				}
				ids := validBotIDs
				corrupt(&ids)
				if err = command.call(ctx, service, ids); err == nil || errors.Is(err, errInjected) || errors.Is(err, ErrWriterDisabled) {
					t.Errorf("invalid %s error = %v", name, err)
				}
			}
			if len(authorizer.requests) != 0 {
				t.Errorf("invalid commands reached the authorizer: %+v", authorizer.requests)
			}
		})
	}
}

// newBotFixture returns a service over a real store with one draft bill of
// 90.00 EUR paid by user-1, in revision 1 and without other participants.
func newBotFixture(t *testing.T) (*BotService, models4splitus.BotBillReadModel) {
	t.Helper()
	store, err := NewDalgoBotBillStore(sneatcoretesting.NewInMemoryTestDB())
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewActiveBotService(store, testBotAuthorizer{}, testPoster{}, testSettlementAuthority{})
	if err != nil {
		t.Fatal(err)
	}
	bill, err := service.CreateDraft(context.Background(), CreateDraftCommand{OperationID: "create", SpaceID: "space1", BillID: "bill-1", ActorUserID: "user-1", Title: "Power", Currency: "EUR", TotalMinor: 9000, ActorPaidMinor: 9000})
	if err != nil {
		t.Fatal(err)
	}
	return service, bill
}

// storedBill returns the bill as the next command would read it.
func storedBill(t *testing.T, service *BotService, ref models4splitus.BillRef) models4splitus.BotBillReadModel {
	t.Helper()
	bill, err := service.ReadBill(context.Background(), "user-1", ref)
	if err != nil {
		t.Fatal(err)
	}
	return bill
}

func TestCreateDraftRejectsInvalidAmountsAndCurrency(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		mutate func(*CreateDraftCommand)
		want   string
	}{
		"zero total":        {func(c *CreateDraftCommand) { c.TotalMinor = 0 }, "positive total"},
		"negative paid":     {func(c *CreateDraftCommand) { c.ActorPaidMinor = -1 }, "valid actor payment"},
		"paid over total":   {func(c *CreateDraftCommand) { c.ActorPaidMinor = 101 }, "valid actor payment"},
		"negative owes":     {func(c *CreateDraftCommand) { c.ActorOwesMinor = -1 }, "valid actor payment"},
		"negative shares":   {func(c *CreateDraftCommand) { c.ActorShares = -1 }, "valid actor payment"},
		"unknown currency":  {func(c *CreateDraftCommand) { c.Currency = "eur" }, "three uppercase letters"},
		"currency too long": {func(c *CreateDraftCommand) { c.Currency = "EURO" }, "three uppercase letters"},
	} {
		service := &BotService{store: newTestBotStore(), gate: activeWriterGate{}, authorizer: testBotAuthorizer{}, now: storageNow}
		cmd := CreateDraftCommand{OperationID: "op", SpaceID: "space1", BillID: "bill-1", ActorUserID: "user-1", Currency: "EUR", TotalMinor: 100, ActorPaidMinor: 100}
		if _, err := service.CreateDraft(context.Background(), cmd); err != nil {
			t.Fatalf("valid draft: %v", err)
		}
		tc.mutate(&cmd)
		if _, err := service.CreateDraft(context.Background(), cmd); err == nil {
			t.Errorf("%s was accepted", name)
		} else {
			requireErrorContains(t, err, tc.want)
		}
	}
}

func TestCreateInlineDraftDerivesAStableBillID(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	service, _ := newBotFixture(t)
	draft := models4splitus.BotInlineDraft{OperationID: "inline-op", SpaceID: "space1", ActorUserID: "user-1", Title: "Taxi", Currency: "USD", TotalMinor: 1250, InlineID: "inline-message"}
	first, err := service.CreateInlineDraft(ctx, draft)
	if err != nil {
		t.Fatal(err)
	}
	if first.Ref.BillID != "inline-"+opaqueDigest("inline-op") || first.TotalMinor != 1250 || first.Title != "Taxi" || !slices.Equal(first.TelegramInlineIDs, []string{"inline-message"}) || first.TelegramMessageIDs != nil {
		t.Fatalf("inline draft = %+v", first)
	}
	replayed, err := service.CreateInlineDraft(ctx, draft)
	if err != nil || replayed.Ref != first.Ref {
		t.Fatalf("replayed inline draft = %+v, err = %v", replayed, err)
	}
}

func TestDraftCommandsChangeOnlyWhatTheyName(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	total, due, comment, blank := int64(12000), "2026-12-31", "Paid by card", "  "
	for name, tc := range map[string]struct {
		call         func(*BotService, models4splitus.BillRef) error
		wantRevision int64
		check        func(models4splitus.BotBillReadModel) bool
	}{
		"edit amount, due date and comment": {
			call: func(s *BotService, ref models4splitus.BillRef) error {
				_, err := s.EditBill(ctx, EditBillCommand{OperationID: "op", ActorUserID: "user-1", Ref: ref, ExpectedRevision: 1, TotalMinor: &total, DueDate: &due, Comment: &comment})
				return err
			}, wantRevision: 2,
			check: func(b models4splitus.BotBillReadModel) bool {
				return b.TotalMinor == 12000 && b.DueDate == due && slices.Equal(b.Comments, []string{comment}) && b.Title == "Power"
			},
		},
		"blank comment is not stored": {
			call: func(s *BotService, ref models4splitus.BillRef) error {
				_, err := s.EditBill(ctx, EditBillCommand{OperationID: "op", ActorUserID: "user-1", Ref: ref, ExpectedRevision: 1, Comment: &blank})
				return err
			}, wantRevision: 2,
			check: func(b models4splitus.BotBillReadModel) bool { return len(b.Comments) == 0 },
		},
		"joining twice keeps one participant": {
			call: func(s *BotService, ref models4splitus.BillRef) error {
				for i, wantJoined := range []bool{true, false} {
					_, joined, err := s.JoinBill(ctx, JoinBillCommand{OperationID: []string{"a", "b"}[i], ActorUserID: "user-2", Ref: ref, ExpectedRevision: int64(i + 1), Member: secondMember})
					if err != nil {
						return err
					}
					if joined != wantJoined {
						return errors.New("wrong joined flag")
					}
				}
				return nil
			}, wantRevision: 2,
			check: func(b models4splitus.BotBillReadModel) bool { return len(b.Members) == 2 },
		},
		"same currency": {
			call: func(s *BotService, ref models4splitus.BillRef) error {
				_, err := s.ChangeCurrency(ctx, ChangeCurrencyCommand{OperationID: "op", ActorUserID: "user-1", Ref: ref, ExpectedRevision: 1, Currency: "EUR"})
				return err
			}, wantRevision: 1,
			check: func(b models4splitus.BotBillReadModel) bool { return b.Currency == "EUR" },
		},
		"shares do not go below zero": {
			call: func(s *BotService, ref models4splitus.BillRef) error {
				_, err := s.ChangeShares(ctx, ChangeSharesCommand{OperationID: "op", ActorUserID: "user-1", Ref: ref, ExpectedRevision: 1, MemberID: "user-1", Delta: -5})
				return err
			}, wantRevision: 2,
			check: func(b models4splitus.BotBillReadModel) bool {
				return b.Members[0].Shares == 0 && b.SplitMode == models4splitus.BotSplitModeShares
			},
		},
		"zero delta after switching to shares": {
			call: func(s *BotService, ref models4splitus.BillRef) error {
				for i, op := range []string{"a", "b"} { // the first call switches the mode, the second changes nothing
					if _, err := s.ChangeShares(ctx, ChangeSharesCommand{OperationID: op, ActorUserID: "user-1", Ref: ref, ExpectedRevision: int64(i + 1), MemberID: "user-1"}); err != nil {
						return err
					}
				}
				return nil
			}, wantRevision: 2,
			check: func(b models4splitus.BotBillReadModel) bool {
				return b.SplitMode == models4splitus.BotSplitModeShares
			},
		},
		"same split mode": {
			call: func(s *BotService, ref models4splitus.BillRef) error {
				_, err := s.ChangeSplitMode(ctx, ChangeSplitModeCommand{OperationID: "op", ActorUserID: "user-1", Ref: ref, ExpectedRevision: 1, Mode: models4splitus.BotSplitModeEqually})
				return err
			}, wantRevision: 1,
			check: func(b models4splitus.BotBillReadModel) bool {
				return b.SplitMode == models4splitus.BotSplitModeEqually
			},
		},
		"assigning the same group twice": {
			call: func(s *BotService, ref models4splitus.BillRef) error {
				for i, op := range []string{"a", "b"} {
					if _, err := s.AssignGroup(ctx, AssignGroupCommand{OperationID: op, ActorUserID: "user-1", Ref: ref, ExpectedRevision: int64(i + 1), GroupID: "group-1"}); err != nil {
						return err
					}
				}
				return nil
			}, wantRevision: 2,
			check: func(b models4splitus.BotBillReadModel) bool { return b.GroupID == "group-1" },
		},
		"deleting twice": {
			call: func(s *BotService, ref models4splitus.BillRef) error {
				for i, op := range []string{"a", "b"} {
					if _, err := s.DeleteBill(ctx, BillStatusCommand{OperationID: op, ActorUserID: "user-1", Ref: ref, ExpectedRevision: int64(i + 1)}); err != nil {
						return err
					}
				}
				return nil
			}, wantRevision: 2,
			check: func(b models4splitus.BotBillReadModel) bool {
				return b.Status == models4splitus.BotBillStatusDeleted && b.PreviousStatus == models4splitus.BotBillStatusDraft
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			service, bill := newBotFixture(t)
			if err := tc.call(service, bill.Ref); err != nil {
				t.Fatal(err)
			}
			if stored := storedBill(t, service, bill.Ref); stored.Revision != tc.wantRevision || !tc.check(stored) {
				t.Fatalf("stored bill = %+v", stored)
			}
		})
	}
}

func TestBillCommandsRejectInvalidStateWithoutChangingTheBill(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	zero := int64(0)
	edit := func(s *BotService, ref models4splitus.BillRef, revision int64, total *int64) error {
		_, err := s.EditBill(ctx, EditBillCommand{OperationID: "op", ActorUserID: "user-1", Ref: ref, ExpectedRevision: revision, TotalMinor: total})
		return err
	}
	status := func(ref models4splitus.BillRef, revision int64) BillStatusCommand {
		return BillStatusCommand{OperationID: "op", ActorUserID: "user-1", Ref: ref, ExpectedRevision: revision}
	}
	deleteDraft := func(s *BotService, ref models4splitus.BillRef) error {
		_, err := s.DeleteBill(ctx, BillStatusCommand{OperationID: "delete", ActorUserID: "user-1", Ref: ref, ExpectedRevision: 1})
		return err
	}
	for name, tc := range map[string]struct {
		prepare func(*BotService, models4splitus.BillRef) error
		call    func(*BotService, models4splitus.BillRef) error
		want    error  // nil when only text identifies the error
		text    string // part of the error text
	}{
		"stale edit":            {call: func(s *BotService, ref models4splitus.BillRef) error { return edit(s, ref, 7, nil) }, want: ErrRevisionConflict},
		"missing revision":      {call: func(s *BotService, ref models4splitus.BillRef) error { return edit(s, ref, 0, nil) }, want: ErrRevisionConflict},
		"zero total":            {call: func(s *BotService, ref models4splitus.BillRef) error { return edit(s, ref, 1, &zero) }, text: "total must be positive"},
		"edit of a deleted one": {prepare: deleteDraft, call: func(s *BotService, ref models4splitus.BillRef) error { return edit(s, ref, 2, nil) }, want: ErrBotBillState},
		"participant without identity": {call: func(s *BotService, ref models4splitus.BillRef) error {
			_, err := s.AddParticipants(ctx, AddParticipantsCommand{OperationID: "op", ActorUserID: "user-1", Ref: ref, ExpectedRevision: 1, Members: []models4splitus.BotBillMember{secondMember, {MemberID: "nobody"}}})
			return err
		}, text: "requires userID or contactID"},
		"participant without ID": {call: func(s *BotService, ref models4splitus.BillRef) error {
			_, _, err := s.JoinBill(ctx, JoinBillCommand{OperationID: "op", ActorUserID: "user-1", Ref: ref, ExpectedRevision: 1, Member: models4splitus.BotBillMember{UserID: "user-2"}})
			return err
		}, text: "memberID is empty"},
		"participant with a negative amount": {call: func(s *BotService, ref models4splitus.BillRef) error {
			_, _, err := s.JoinBill(ctx, JoinBillCommand{OperationID: "op", ActorUserID: "user-1", Ref: ref, ExpectedRevision: 1, Member: models4splitus.BotBillMember{MemberID: "user-2", UserID: "user-2", OwesMinor: -1}})
			return err
		}, text: "must be non-negative"},
		"unknown currency": {call: func(s *BotService, ref models4splitus.BillRef) error {
			_, err := s.ChangeCurrency(ctx, ChangeCurrencyCommand{OperationID: "op", ActorUserID: "user-1", Ref: ref, ExpectedRevision: 1, Currency: "euro"})
			return err
		}, text: "three uppercase letters"},
		"shares of a stranger": {call: func(s *BotService, ref models4splitus.BillRef) error {
			_, err := s.ChangeShares(ctx, ChangeSharesCommand{OperationID: "op", ActorUserID: "user-1", Ref: ref, ExpectedRevision: 1, MemberID: "stranger", Delta: 1})
			return err
		}, want: ErrParticipantNotFound, text: "stranger"},
		"unknown split mode": {call: func(s *BotService, ref models4splitus.BillRef) error {
			_, err := s.ChangeSplitMode(ctx, ChangeSplitModeCommand{OperationID: "op", ActorUserID: "user-1", Ref: ref, ExpectedRevision: 1, Mode: "by-weight"})
			return err
		}, text: "unknown Splitus split mode"},
		"finalizing a bill of one participant": {call: func(s *BotService, ref models4splitus.BillRef) error {
			_, err := s.FinalizeBill(ctx, FinalizeBillCommand{OperationID: "op", ActorUserID: "user-1", Ref: ref, ExpectedRevision: 1})
			return err
		}, text: "at least two participants"},
		"posting a draft": {call: func(s *BotService, ref models4splitus.BillRef) error {
			_, err := s.PostFinalizedBill(ctx, PostFinalizedBillCommand{OperationID: "op", ActorUserID: "user-1", Ref: ref, ExpectedRevision: 1})
			return err
		}, want: ErrBotBillState},
		"posting a stale revision": {call: func(s *BotService, ref models4splitus.BillRef) error {
			_, err := s.PostFinalizedBill(ctx, PostFinalizedBillCommand{OperationID: "op", ActorUserID: "user-1", Ref: ref, ExpectedRevision: 2})
			return err
		}, want: ErrRevisionConflict},
		"stale delete": {call: func(s *BotService, ref models4splitus.BillRef) error {
			_, err := s.DeleteBill(ctx, status(ref, 2))
			return err
		}, want: ErrRevisionConflict},
		"stale restore": {prepare: deleteDraft, call: func(s *BotService, ref models4splitus.BillRef) error {
			_, err := s.RestoreBill(ctx, status(ref, 1))
			return err
		}, want: ErrRevisionConflict},
		"restoring a bill that is not deleted": {call: func(s *BotService, ref models4splitus.BillRef) error {
			_, err := s.RestoreBill(ctx, status(ref, 1))
			return err
		}, want: ErrBotBillState},
		"stale group": {call: func(s *BotService, ref models4splitus.BillRef) error {
			_, err := s.AssignGroup(ctx, AssignGroupCommand{OperationID: "op", ActorUserID: "user-1", Ref: ref, ExpectedRevision: 2, GroupID: "group-1"})
			return err
		}, want: ErrRevisionConflict},
		"group of a deleted bill": {prepare: deleteDraft, call: func(s *BotService, ref models4splitus.BillRef) error {
			_, err := s.AssignGroup(ctx, AssignGroupCommand{OperationID: "op", ActorUserID: "user-1", Ref: ref, ExpectedRevision: 2, GroupID: "group-1"})
			return err
		}, want: ErrBotBillState},
	} {
		t.Run(name, func(t *testing.T) {
			service, bill := newBotFixture(t)
			if tc.prepare != nil {
				if err := tc.prepare(service, bill.Ref); err != nil {
					t.Fatal(err)
				}
			}
			before := storedBill(t, service, bill.Ref)
			err := tc.call(service, bill.Ref)
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			requireErrorContains(t, err, tc.text)
			if after := storedBill(t, service, bill.Ref); after.Revision != before.Revision || after.Status != before.Status || len(after.Members) != len(before.Members) {
				t.Fatalf("rejected command changed the bill: %+v -> %+v", before, after)
			}
		})
	}
}

func TestRestoreBillWithoutRecordedPreviousStatusReturnsToDraft(t *testing.T) {
	t.Parallel()
	store := newTestBotStore()
	ref := models4splitus.BillRef{SpaceID: "space1", BillID: "bill-1"}
	deletedAt := storageNow()
	store.bills[ref] = models4splitus.BotBillReadModel{Ref: ref, Revision: 3, Status: models4splitus.BotBillStatusDeleted, DeletedAt: &deletedAt}
	service := &BotService{store: store, gate: activeWriterGate{}, authorizer: testBotAuthorizer{}, now: storageNow}
	bill, err := service.RestoreBill(context.Background(), BillStatusCommand{OperationID: "op", ActorUserID: "user-1", Ref: ref, ExpectedRevision: 3})
	if err != nil || bill.Status != models4splitus.BotBillStatusDraft || bill.DeletedAt != nil || bill.Revision != 4 {
		t.Fatalf("restored bill = %+v, err = %v", bill, err)
	}
}

func finalizeFixture(t *testing.T, service *BotService, ref models4splitus.BillRef) models4splitus.BotBillReadModel {
	t.Helper()
	ctx := context.Background()
	if _, _, err := service.JoinBill(ctx, JoinBillCommand{OperationID: "join", ActorUserID: "user-2", Ref: ref, ExpectedRevision: 1, Member: secondMember}); err != nil {
		t.Fatal(err)
	}
	bill, err := service.FinalizeBill(ctx, FinalizeBillCommand{OperationID: "finalize", ActorUserID: "user-1", Ref: ref, ExpectedRevision: 2})
	if err != nil {
		t.Fatal(err)
	}
	return bill
}

func TestPostFinalizedBillKeepsTheBillWhenPostingCannotComplete(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	service, draft := newBotFixture(t)
	bill := finalizeFixture(t, service, draft.Ref)
	cmd := PostFinalizedBillCommand{OperationID: "post", ActorUserID: "user-1", Ref: bill.Ref, ExpectedRevision: bill.Revision}

	service.gate = closedWriterGate{}
	if _, err := service.PostFinalizedBill(ctx, cmd); !errors.Is(err, ErrWriterDisabled) {
		t.Fatalf("closed gate error = %v", err)
	}
	service.gate = activeWriterGate{}
	outage := errors.New("Debtus is down")
	service.poster = failingPorts{err: outage}
	if _, err := service.PostFinalizedBill(ctx, cmd); !errors.Is(err, outage) {
		t.Fatalf("poster error = %v", err)
	}
	// Another command wins while the poster is working.
	service.poster = posterFunc(func() {
		if _, err := service.AssignGroup(ctx, AssignGroupCommand{OperationID: "group", ActorUserID: "user-1", Ref: bill.Ref, ExpectedRevision: bill.Revision, GroupID: "group-1"}); err != nil {
			t.Error(err)
		}
	})
	if _, err := service.PostFinalizedBill(ctx, cmd); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("concurrent change error = %v", err)
	}
	if stored := storedBill(t, service, bill.Ref); stored.PostingStatus != "" || stored.GroupID != "group-1" {
		t.Fatalf("stored bill = %+v", stored)
	}
}

type posterFunc func()

func (f posterFunc) PostFinalizedBill(ctx context.Context, operationID, actorUserID string, bill models4splitus.BotBillReadModel) (BotPostingResult, error) {
	f()
	return testPoster{}.PostFinalizedBill(ctx, operationID, actorUserID, bill)
}

func TestSettleReportsAuthorityFailureWithoutSavingASettlement(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestBotStore()
	outage := errors.New("Debtus is down")
	service := &BotService{store: store, gate: activeWriterGate{}, authorizer: testBotAuthorizer{}, settlements: failingPorts{err: outage}, now: storageNow}
	cmd := SettleCommand{OperationID: "op", ActorUserID: "user-1", SpaceID: "space1", FromMemberID: "user-1", ToMemberID: "user-2", Currency: "EUR", AmountMinor: 10}
	if _, err := service.Settle(ctx, cmd); !errors.Is(err, outage) || len(store.settlements) != 0 {
		t.Fatalf("settle error = %v, saved = %+v", err, store.settlements)
	}
	for name, mutate := range map[string]func(*SettleCommand){
		"no payer":         func(c *SettleCommand) { c.FromMemberID = "" },
		"no payee":         func(c *SettleCommand) { c.ToMemberID = "" },
		"same member":      func(c *SettleCommand) { c.ToMemberID = c.FromMemberID },
		"zero amount":      func(c *SettleCommand) { c.AmountMinor = 0 },
		"unknown currency": func(c *SettleCommand) { c.Currency = "€" },
	} {
		invalid := cmd
		mutate(&invalid)
		if _, err := service.Settle(ctx, invalid); err == nil || errors.Is(err, outage) {
			t.Errorf("%s: error = %v", name, err)
		}
	}
}

func TestSpaceAndQueryCommandsRejectInvalidArguments(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	service, _ := newBotFixture(t)
	settings := func(currency string, mode models4splitus.BotSplitMode) error {
		_, err := service.SetSpaceSettings(ctx, SetSpaceSettingsCommand{OperationID: "op", ActorUserID: "user-1", SpaceID: "space1", PrimaryCurrency: currency, SplitMode: mode})
		return err
	}
	requireErrorContains(t, settings("euro", ""), "primary currency")
	requireErrorContains(t, settings("", "by-weight"), "split mode")
	_, _, err := service.UpsertSpaceMembers(ctx, UpsertSpaceMembersCommand{OperationID: "op", ActorUserID: "user-1", SpaceID: "space1", Members: []models4splitus.BotBillMember{{MemberID: "nobody"}}})
	requireErrorContains(t, err, "requires userID or contactID")
	_, err = service.BindChat(ctx, BindChatCommand{OperationID: "op", ActorUserID: "user-1", Binding: models4splitus.BotChatBinding{SpaceID: "space1"}})
	requireErrorContains(t, err, "chat IDs")
	for _, limit := range []int{0, 51} {
		_, err = service.SearchInline(ctx, "user-1", "space1", "", limit)
		requireErrorContains(t, err, "between 1 and 50")
	}
	_, err = service.ListOutstandingForUser(ctx, "user-1", "space1", "")
	requireErrorContains(t, err, "userID")
	_, err = service.ReadUserSummary(ctx, "user-1", "space1", "")
	requireErrorContains(t, err, "userID")
	group, err := service.ReadGroup(ctx, "user-1", "space1")
	if err != nil || len(group.Space.Members) != 0 || group.Chat.ChatID != 0 {
		t.Fatalf("rejected commands changed the group: %+v, err = %v", group, err)
	}
}

func TestCallbacksResolveLegacyBillAndAssignItsGroupOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	service, _ := newBotFixture(t)
	load := func(operationID, billID, groupID string) (models4splitus.BotBillReadModel, error) {
		return service.LoadBillForCallback(ctx, CallbackBillCommand{OperationID: operationID, ActorUserID: "user-1", BillID: billID, GroupID: groupID})
	}
	if bill, err := load("", "bill-1", ""); err != nil || bill.Revision != 1 || bill.GroupID != "" {
		t.Fatalf("callback without group = %+v, err = %v", bill, err)
	}
	_, err := load("", "bill-1", "group-1")
	requireErrorContains(t, err, "requires an operation ID")
	if bill, err := load("assign", "bill-1", "group-1"); err != nil || bill.Revision != 2 || bill.GroupID != "group-1" {
		t.Fatalf("callback with group = %+v, err = %v", bill, err)
	}
	if bill, err := load("", "bill-1", "group-1"); err != nil || bill.Revision != 2 {
		t.Fatalf("repeated callback = %+v, err = %v", bill, err)
	}
	if _, err = load("", "unknown", ""); !errors.Is(err, ErrBotBillNotFound) {
		t.Fatalf("unknown bill error = %v", err)
	}
	for _, ids := range [][2]string{{"", "bill-1"}, {"user-1", ""}} {
		if _, err = service.ResolveLegacyBill(ctx, ids[0], ids[1]); err == nil {
			t.Errorf("legacy resolution of actor %q, bill %q was accepted", ids[0], ids[1])
		}
	}
	service.authorizer = &recordingBotAuthorizer{err: errors.New("no")}
	if _, err = service.ResolveLegacyBill(ctx, "user-1", "bill-1"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("unauthorized resolution error = %v", err)
	}
}

func TestRetriedTransactionsReportWhatWasCommitted(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	service, draft := newBotFixture(t)
	store := service.store.(*DalgoBotBillStore)
	store.db = &faultDB{DB: store.db, replayTx: true}
	_, added, err := service.UpsertSpaceMembers(ctx, UpsertSpaceMembersCommand{OperationID: "members", ActorUserID: "user-1", SpaceID: "space1", Members: []models4splitus.BotBillMember{secondMember, secondMember}})
	if err != nil || len(added) != 1 || added[0] != secondMember {
		t.Fatalf("added = %+v, err = %v", added, err)
	}
	// The first attempt joins, but loses to a concurrent join of the same member.
	joinedMeanwhile := false
	service.store = attemptTwice{BotBillStore: store, between: func() {
		joinedMeanwhile = true
		if _, err := store.Update(ctx, "concurrent", opaqueDigest("concurrent"), draft.Ref, func(bill *models4splitus.BotBillReadModel) error {
			bill.Members = append(bill.Members, secondMember)
			return nil
		}); err != nil {
			t.Error(err)
		}
	}}
	bill, joined, err := service.JoinBill(ctx, JoinBillCommand{OperationID: "join", ActorUserID: "user-2", Ref: draft.Ref, ExpectedRevision: 1, Member: secondMember})
	if err != nil || !joinedMeanwhile || joined || len(bill.Members) != 2 {
		t.Fatalf("joined = %v, bill = %+v, err = %v", joined, bill, err)
	}
}

// attemptTwice abandons the first attempt of an update, as a contended
// transaction does, and lets a concurrent change commit before the second.
type attemptTwice struct {
	BotBillStore
	between func()
}

func (s attemptTwice) Update(ctx context.Context, operationID, digest string, ref models4splitus.BillRef, update func(*models4splitus.BotBillReadModel) error) (models4splitus.BotBillReadModel, error) {
	bill, err := s.Read(ctx, ref)
	if err != nil {
		return bill, err
	}
	if err = update(&bill); err != nil {
		return bill, err
	}
	s.between()
	return s.BotBillStore.Update(ctx, operationID, digest, ref, update)
}

func TestBotCommandDigestIdentifiesOperationAndCommand(t *testing.T) {
	t.Parallel()
	base := botCommandDigest("bill.edit", CreateDraftCommand{Title: "a"})
	if base != botCommandDigest("bill.edit", CreateDraftCommand{Title: "a"}) || base == botCommandDigest("bill.edit", CreateDraftCommand{Title: "b"}) || base == botCommandDigest("bill.join", CreateDraftCommand{Title: "a"}) {
		t.Fatal("digest does not identify the command")
	}
	defer func() {
		if recover() == nil {
			t.Fatal("a command that cannot be encoded got a digest")
		}
	}()
	botCommandDigest("bill.edit", make(chan int))
}

func TestWriterGateAdmitsOnlySplitusOperations(t *testing.T) {
	t.Parallel()
	lease, err := activeWriterGate{}.Enter(context.Background(), WriterSplitus, "bill.save")
	if err != nil || lease.Release(context.Background()) != nil {
		t.Fatalf("lease = %v, err = %v", lease, err)
	}
	for _, denied := range []struct {
		writer    WriterID
		operation string
	}{{"debtus", "bill.save"}, {WriterSplitus, ""}} {
		if _, err := (activeWriterGate{}).Enter(context.Background(), denied.writer, denied.operation); !errors.Is(err, ErrWriterDisabled) {
			t.Errorf("writer %q, operation %q: %v", denied.writer, denied.operation, err)
		}
	}
}
