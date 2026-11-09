package app4splitus

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/debtus/contract4debtus"
	"github.com/sneat-co/splitus/backend/models4splitus"
)

var (
	ErrBotBillNotFound     = errors.New("splitus bot bill was not found")
	ErrBotBillState        = errors.New("splitus bot bill state does not allow the command")
	ErrRevisionConflict    = errors.New("splitus bot bill revision conflicts with the command")
	ErrParticipantNotFound = errors.New("splitus bill participant was not found")
	ErrOperationConflict   = errors.New("splitus operation ID was reused for a different command")
)

type LegacyBillLocator interface {
	ResolveLegacyBill(context.Context, string) (models4splitus.BillRef, error)
}

type BotAuthorizationRequest struct {
	ActorUserID string
	Action      string
	Ref         models4splitus.BillRef
}

type BotAuthorizer interface {
	AuthorizeBotAccess(context.Context, BotAuthorizationRequest) error
}

// BotBillStore owns persistence beneath /spaces/{spaceID}/ext/splitus. Create
// and Update must be idempotent by operationID and reject reuse with a
// different command payload. Update must apply the callback atomically.
type BotBillStore interface {
	LegacyBillLocator
	Create(context.Context, string, string, models4splitus.BotBillReadModel) (models4splitus.BotBillReadModel, error)
	Read(context.Context, models4splitus.BillRef) (models4splitus.BotBillReadModel, error)
	Update(context.Context, string, string, models4splitus.BillRef, func(*models4splitus.BotBillReadModel) error) (models4splitus.BotBillReadModel, error)
	ListOutstandingForUser(context.Context, string, string) ([]models4splitus.BotBillSummary, error)
	ListBillsForSpace(context.Context, string) ([]models4splitus.BotBillSummary, error)
	ReadGroup(context.Context, string) (models4splitus.BotGroupReadModel, error)
	ReadUserSummary(context.Context, string, string) (models4splitus.BotUserSummary, error)
	UpdateSpace(context.Context, string, string, string, func(*models4splitus.BotSpaceSummary) error) (models4splitus.BotSpaceSummary, error)
	SaveSettlement(context.Context, string, string, models4splitus.BotSettlementReadModel) (models4splitus.BotSettlementReadModel, error)
	ListSettlements(context.Context, string, string) ([]models4splitus.BotSettlementReadModel, error)
	SearchInline(context.Context, string, string, string, int) ([]models4splitus.BotBillSummary, error)
	BindChat(context.Context, string, models4splitus.BotChatBinding) (models4splitus.BotChatBinding, error)
}

type FinalizedBillPoster interface {
	PostFinalizedBill(context.Context, string, string, models4splitus.BotBillReadModel) (BotPostingResult, error)
}

type BotPostingResult struct {
	Status        contract4debtus.PostingStatus
	DebtusSource  contract4debtus.SourceRef
	DebtusBillIDs []string
	ReturnChain   []string
}

type SettlementAuthority interface {
	Settle(context.Context, SettleCommand) (models4splitus.BotSettlementReadModel, error)
}

type BotService struct {
	store       BotBillStore
	gate        WriterGate
	authorizer  BotAuthorizer
	poster      FinalizedBillPoster
	settlements SettlementAuthority
	now         func() time.Time
}

// NewActiveBotService creates the Splitus-owned bot runtime after the direct
// cutover from the retired Debtus implementation.
func NewActiveBotService(store BotBillStore, authorizer BotAuthorizer, poster FinalizedBillPoster, settlements SettlementAuthority) (*BotService, error) {
	return newBotService(store, activeWriterGate{}, authorizer, poster, settlements)
}

func newBotService(store BotBillStore, gate WriterGate, authorizer BotAuthorizer, poster FinalizedBillPoster, settlements SettlementAuthority) (*BotService, error) {
	if store == nil {
		return nil, errors.New("splitus bot store is required")
	}
	if gate == nil {
		return nil, errors.New("splitus writer gate is required")
	}
	if authorizer == nil {
		return nil, errors.New("trusted Splitus bot authorizer is required")
	}
	if poster == nil {
		return nil, errors.New("splitus finalized-bill poster is required")
	}
	if settlements == nil {
		return nil, errors.New("debtus settlement authority is required")
	}
	return &BotService{store: store, gate: gate, authorizer: authorizer, poster: poster, settlements: settlements, now: storageNow}, nil
}

type CreateDraftCommand struct {
	OperationID       string
	SpaceID           string
	BillID            string
	ActorUserID       string
	Title             string
	Currency          string
	TotalMinor        int64
	ActorPaidMinor    int64
	ActorOwesMinor    int64
	ActorShares       int
	ActorAdjustment   int64
	InlineMessageID   string
	TelegramMessageID string
}

type EditBillCommand struct {
	OperationID      string
	Ref              models4splitus.BillRef
	ActorUserID      string
	ExpectedRevision int64
	Title            *string
	TotalMinor       *int64
	DueDate          *string
	Comment          *string
}

type AddParticipantsCommand struct {
	OperationID      string
	Ref              models4splitus.BillRef
	ActorUserID      string
	ExpectedRevision int64
	Members          []models4splitus.BotBillMember
}

type JoinBillCommand struct {
	OperationID      string
	Ref              models4splitus.BillRef
	ActorUserID      string
	ExpectedRevision int64
	Member           models4splitus.BotBillMember
}

type ChangeCurrencyCommand struct {
	OperationID, ActorUserID, Currency string
	Ref                                models4splitus.BillRef
	ExpectedRevision                   int64
}

type ChangeSharesCommand struct {
	OperationID, ActorUserID, MemberID string
	Ref                                models4splitus.BillRef
	ExpectedRevision                   int64
	Delta                              int
}

type ChangeSplitModeCommand struct {
	OperationID, ActorUserID string
	Ref                      models4splitus.BillRef
	ExpectedRevision         int64
	Mode                     models4splitus.BotSplitMode
}

type FinalizeBillCommand struct {
	OperationID, ActorUserID string
	Ref                      models4splitus.BillRef
	ExpectedRevision         int64
}

type PostFinalizedBillCommand struct {
	OperationID, ActorUserID string
	Ref                      models4splitus.BillRef
	ExpectedRevision         int64
}

type BillStatusCommand struct {
	OperationID, ActorUserID string
	Ref                      models4splitus.BillRef
	ExpectedRevision         int64
}

type AssignGroupCommand struct {
	OperationID, ActorUserID, GroupID string
	Ref                               models4splitus.BillRef
	ExpectedRevision                  int64
}

type SettleCommand struct {
	OperationID, ActorUserID string
	SpaceID                  string
	FromMemberID             string
	ToMemberID               string
	Currency                 string
	AmountMinor              int64
	BillIDs                  []string
}

type BindChatCommand struct {
	OperationID, ActorUserID string
	Binding                  models4splitus.BotChatBinding
}

type CallbackBillCommand struct {
	OperationID, ActorUserID string
	BillID                   string
	GroupID                  string
}

type UpsertSpaceMembersCommand struct {
	OperationID, ActorUserID, SpaceID string
	Members                           []models4splitus.BotBillMember
}

type SetSpaceSettingsCommand struct {
	OperationID, ActorUserID, SpaceID string
	PrimaryCurrency                   string
	SplitMode                         models4splitus.BotSplitMode
}

type BotApplication interface {
	CreateDraft(context.Context, CreateDraftCommand) (models4splitus.BotBillReadModel, error)
	CreateInlineDraft(context.Context, models4splitus.BotInlineDraft) (models4splitus.BotBillReadModel, error)
	EditBill(context.Context, EditBillCommand) (models4splitus.BotBillReadModel, error)
	AddParticipants(context.Context, AddParticipantsCommand) (models4splitus.BotBillReadModel, error)
	JoinBill(context.Context, JoinBillCommand) (models4splitus.BotBillReadModel, bool, error)
	ChangeCurrency(context.Context, ChangeCurrencyCommand) (models4splitus.BotBillReadModel, error)
	ChangeShares(context.Context, ChangeSharesCommand) (models4splitus.BotBillReadModel, error)
	ChangeSplitMode(context.Context, ChangeSplitModeCommand) (models4splitus.BotBillReadModel, error)
	FinalizeBill(context.Context, FinalizeBillCommand) (models4splitus.BotBillReadModel, error)
	PostFinalizedBill(context.Context, PostFinalizedBillCommand) (models4splitus.BotBillReadModel, error)
	DeleteBill(context.Context, BillStatusCommand) (models4splitus.BotBillReadModel, error)
	RestoreBill(context.Context, BillStatusCommand) (models4splitus.BotBillReadModel, error)
	AssignGroup(context.Context, AssignGroupCommand) (models4splitus.BotBillReadModel, error)
	LoadBillForCallback(context.Context, CallbackBillCommand) (models4splitus.BotBillReadModel, error)
	UpsertSpaceMembers(context.Context, UpsertSpaceMembersCommand) (models4splitus.BotSpaceSummary, []models4splitus.BotBillMember, error)
	SetSpaceSettings(context.Context, SetSpaceSettingsCommand) (models4splitus.BotSpaceSummary, error)
	ResolveLegacyBill(context.Context, string, string) (models4splitus.BillRef, error)
	ReadBill(context.Context, string, models4splitus.BillRef) (models4splitus.BotBillReadModel, error)
	ListOutstandingForUser(context.Context, string, string, string) ([]models4splitus.BotBillSummary, error)
	ListBillsForSpace(context.Context, string, string) ([]models4splitus.BotBillSummary, error)
	ReadGroup(context.Context, string, string) (models4splitus.BotGroupReadModel, error)
	ReadUserSummary(context.Context, string, string, string) (models4splitus.BotUserSummary, error)
	Settle(context.Context, SettleCommand) (models4splitus.BotSettlementReadModel, error)
	ListSettlements(context.Context, string, string) ([]models4splitus.BotSettlementReadModel, error)
	SearchInline(context.Context, string, string, string, int) ([]models4splitus.BotBillSummary, error)
	BindChat(context.Context, BindChatCommand) (models4splitus.BotChatBinding, error)
}

var _ BotApplication = (*BotService)(nil)

func (s *BotService) CreateDraft(ctx context.Context, cmd CreateDraftCommand) (models4splitus.BotBillReadModel, error) {
	if err := validateOperation(cmd.OperationID, cmd.ActorUserID); err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	ref := models4splitus.BillRef{SpaceID: cmd.SpaceID, BillID: cmd.BillID}
	if err := validateBillRef(ref); err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	if cmd.TotalMinor <= 0 || cmd.ActorPaidMinor < 0 || cmd.ActorPaidMinor > cmd.TotalMinor || cmd.ActorOwesMinor < 0 || cmd.ActorShares < 0 {
		return models4splitus.BotBillReadModel{}, errors.New("splitus draft requires a positive total and a valid actor payment")
	}
	if cmd.Currency != "" && !validCurrency(cmd.Currency) {
		return models4splitus.BotBillReadModel{}, errors.New("currency must be empty or three uppercase letters")
	}
	now := s.now().UTC()
	if err := s.authorize(ctx, cmd.ActorUserID, "bill.create-draft", ref); err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	bill := models4splitus.BotBillReadModel{
		Ref: ref, Revision: 1, Status: models4splitus.BotBillStatusDraft, SplitMode: models4splitus.BotSplitModeEqually,
		Title: cmd.Title, Currency: cmd.Currency, TotalMinor: cmd.TotalMinor, CreatorUserID: cmd.ActorUserID,
		RecorderUserID: cmd.ActorUserID, CreatedAt: now, UpdatedAt: now,
		Members: []models4splitus.BotBillMember{{MemberID: cmd.ActorUserID, UserID: cmd.ActorUserID, Shares: cmd.ActorShares, PaidMinor: cmd.ActorPaidMinor, OwesMinor: cmd.ActorOwesMinor, Adjustment: cmd.ActorAdjustment}},
	}
	if cmd.InlineMessageID != "" {
		bill.TelegramInlineIDs = []string{cmd.InlineMessageID}
	}
	if cmd.TelegramMessageID != "" {
		bill.TelegramMessageIDs = []string{cmd.TelegramMessageID}
	}
	lease, err := s.gate.Enter(ctx, WriterSplitus, "bill.create-draft")
	if err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	defer releaseLease(ctx, lease)
	commandDigest, err := botCommandDigest("bill.create-draft", cmd)
	if err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	return s.store.Create(ctx, cmd.OperationID, commandDigest, bill)
}

func (s *BotService) CreateInlineDraft(ctx context.Context, cmd models4splitus.BotInlineDraft) (models4splitus.BotBillReadModel, error) {
	return s.CreateDraft(ctx, CreateDraftCommand{OperationID: cmd.OperationID, SpaceID: cmd.SpaceID, BillID: inlineBillID(cmd.OperationID), ActorUserID: cmd.ActorUserID, Title: cmd.Title, Currency: cmd.Currency, TotalMinor: cmd.TotalMinor, InlineMessageID: cmd.InlineID})
}

func (s *BotService) EditBill(ctx context.Context, cmd EditBillCommand) (models4splitus.BotBillReadModel, error) {
	return s.updateDraft(ctx, cmd.OperationID, cmd.ActorUserID, cmd.Ref, cmd.ExpectedRevision, "bill.edit", cmd, func(bill *models4splitus.BotBillReadModel) error {
		if cmd.Title != nil {
			bill.Title = *cmd.Title
		}
		if cmd.TotalMinor != nil {
			if *cmd.TotalMinor <= 0 {
				return errors.New("bill total must be positive")
			}
			bill.TotalMinor = *cmd.TotalMinor
		}
		if cmd.DueDate != nil {
			bill.DueDate = *cmd.DueDate
		}
		if cmd.Comment != nil && strings.TrimSpace(*cmd.Comment) != "" {
			bill.Comments = append(bill.Comments, *cmd.Comment)
		}
		return nil
	})
}

func (s *BotService) AddParticipants(ctx context.Context, cmd AddParticipantsCommand) (models4splitus.BotBillReadModel, error) {
	return s.updateDraftConditional(ctx, cmd.OperationID, cmd.ActorUserID, cmd.Ref, cmd.ExpectedRevision, "bill.add-participants", cmd, func(bill *models4splitus.BotBillReadModel) (bool, error) {
		seen := memberIDs(bill.Members)
		changed := false
		for _, member := range cmd.Members {
			if err := validateMember(member); err != nil {
				return false, err
			}
			if !seen[member.MemberID] {
				bill.Members = append(bill.Members, member)
				seen[member.MemberID] = true
				changed = true
			}
		}
		return changed, nil
	})
}

func (s *BotService) JoinBill(ctx context.Context, cmd JoinBillCommand) (models4splitus.BotBillReadModel, bool, error) {
	joined := false
	bill, err := s.updateDraftConditional(ctx, cmd.OperationID, cmd.ActorUserID, cmd.Ref, cmd.ExpectedRevision, "bill.join", cmd, func(bill *models4splitus.BotBillReadModel) (bool, error) {
		if err := validateMember(cmd.Member); err != nil {
			return false, err
		}
		if memberIDs(bill.Members)[cmd.Member.MemberID] {
			return false, nil
		}
		bill.Members = append(bill.Members, cmd.Member)
		joined = true
		return true, nil
	})
	return bill, joined, err
}

func (s *BotService) ChangeCurrency(ctx context.Context, cmd ChangeCurrencyCommand) (models4splitus.BotBillReadModel, error) {
	if !validCurrency(cmd.Currency) {
		return models4splitus.BotBillReadModel{}, errors.New("currency must be three uppercase letters")
	}
	return s.updateDraftConditional(ctx, cmd.OperationID, cmd.ActorUserID, cmd.Ref, cmd.ExpectedRevision, "bill.change-currency", cmd, func(bill *models4splitus.BotBillReadModel) (bool, error) {
		if bill.Currency == cmd.Currency {
			return false, nil
		}
		bill.Currency = cmd.Currency
		return true, nil
	})
}

func (s *BotService) ChangeShares(ctx context.Context, cmd ChangeSharesCommand) (models4splitus.BotBillReadModel, error) {
	return s.updateDraftConditional(ctx, cmd.OperationID, cmd.ActorUserID, cmd.Ref, cmd.ExpectedRevision, "bill.change-shares", cmd, func(bill *models4splitus.BotBillReadModel) (bool, error) {
		for i := range bill.Members {
			if bill.Members[i].MemberID == cmd.MemberID {
				if cmd.Delta == 0 && bill.SplitMode == models4splitus.BotSplitModeShares {
					return false, nil
				}
				bill.Members[i].Shares += cmd.Delta
				if bill.Members[i].Shares < 0 {
					bill.Members[i].Shares = 0
				}
				bill.SplitMode = models4splitus.BotSplitModeShares
				return true, nil
			}
		}
		return false, fmt.Errorf("%w: %s", ErrParticipantNotFound, cmd.MemberID)
	})
}

func (s *BotService) ChangeSplitMode(ctx context.Context, cmd ChangeSplitModeCommand) (models4splitus.BotBillReadModel, error) {
	if !validSplitMode(cmd.Mode) {
		return models4splitus.BotBillReadModel{}, errors.New("unknown Splitus split mode")
	}
	return s.updateDraftConditional(ctx, cmd.OperationID, cmd.ActorUserID, cmd.Ref, cmd.ExpectedRevision, "bill.change-split-mode", cmd, func(bill *models4splitus.BotBillReadModel) (bool, error) {
		if bill.SplitMode == cmd.Mode {
			return false, nil
		}
		bill.SplitMode = cmd.Mode
		return true, nil
	})
}

func (s *BotService) FinalizeBill(ctx context.Context, cmd FinalizeBillCommand) (models4splitus.BotBillReadModel, error) {
	return s.updateDraft(ctx, cmd.OperationID, cmd.ActorUserID, cmd.Ref, cmd.ExpectedRevision, "bill.finalize", cmd, func(bill *models4splitus.BotBillReadModel) error {
		if bill.TotalMinor <= 0 || !validCurrency(bill.Currency) || len(bill.Members) < 2 {
			return errors.New("finalization requires a positive total, currency, and at least two participants")
		}
		bill.Status = models4splitus.BotBillStatusOutstanding
		return nil
	})
}

func (s *BotService) PostFinalizedBill(ctx context.Context, cmd PostFinalizedBillCommand) (models4splitus.BotBillReadModel, error) {
	if err := validateOperation(cmd.OperationID, cmd.ActorUserID); err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	if err := validateBillRef(cmd.Ref); err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	if err := s.authorize(ctx, cmd.ActorUserID, "bill.post", cmd.Ref); err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	commandDigest, err := botCommandDigest("bill.post", cmd)
	if err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	bill, err := s.store.Read(ctx, cmd.Ref)
	if err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	if err = requireRevision(bill, cmd.ExpectedRevision); err != nil {
		// The first response may have been lost after the durable operation
		// receipt was committed. Let the store replay that receipt before
		// reporting a revision conflict; a different or absent operation still
		// fails inside the callback without reaching the financial provider.
		return s.store.Update(ctx, cmd.OperationID, commandDigest, cmd.Ref, func(current *models4splitus.BotBillReadModel) error {
			return requireRevision(*current, cmd.ExpectedRevision)
		})
	}
	if bill.Status != models4splitus.BotBillStatusOutstanding {
		return models4splitus.BotBillReadModel{}, ErrBotBillState
	}
	lease, err := s.gate.Enter(ctx, WriterSplitus, "bill.post")
	if err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	defer releaseLease(ctx, lease)
	posting, err := s.poster.PostFinalizedBill(ctx, cmd.OperationID, cmd.ActorUserID, bill)
	if err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	return s.store.Update(ctx, cmd.OperationID, commandDigest, cmd.Ref, func(current *models4splitus.BotBillReadModel) error {
		if err := requireRevision(*current, cmd.ExpectedRevision); err != nil {
			return err
		}
		current.PostingStatus = posting.Status
		current.DebtusSource = &posting.DebtusSource
		current.DebtusBillIDs = append([]string(nil), posting.DebtusBillIDs...)
		current.ReturnChain = append([]string(nil), posting.ReturnChain...)
		bumpBill(current, s.now())
		return nil
	})
}

func (s *BotService) DeleteBill(ctx context.Context, cmd BillStatusCommand) (models4splitus.BotBillReadModel, error) {
	return s.updateAny(ctx, cmd.OperationID, cmd.ActorUserID, cmd.Ref, "bill.delete", cmd, func(bill *models4splitus.BotBillReadModel) error {
		if err := requireRevision(*bill, cmd.ExpectedRevision); err != nil {
			return err
		}
		if bill.Status == models4splitus.BotBillStatusDeleted {
			return nil
		}
		bill.PreviousStatus = bill.Status
		bill.Status = models4splitus.BotBillStatusDeleted
		now := s.now().UTC()
		bill.DeletedAt = &now
		bumpBill(bill, now)
		return nil
	})
}

func (s *BotService) RestoreBill(ctx context.Context, cmd BillStatusCommand) (models4splitus.BotBillReadModel, error) {
	return s.updateAny(ctx, cmd.OperationID, cmd.ActorUserID, cmd.Ref, "bill.restore", cmd, func(bill *models4splitus.BotBillReadModel) error {
		if err := requireRevision(*bill, cmd.ExpectedRevision); err != nil {
			return err
		}
		if bill.Status != models4splitus.BotBillStatusDeleted {
			return ErrBotBillState
		}
		bill.Status = bill.PreviousStatus
		if bill.Status == "" || bill.Status == models4splitus.BotBillStatusDeleted {
			bill.Status = models4splitus.BotBillStatusDraft
		}
		bill.PreviousStatus = ""
		bill.DeletedAt = nil
		bumpBill(bill, s.now())
		return nil
	})
}

func (s *BotService) AssignGroup(ctx context.Context, cmd AssignGroupCommand) (models4splitus.BotBillReadModel, error) {
	return s.updateAny(ctx, cmd.OperationID, cmd.ActorUserID, cmd.Ref, "bill.assign-group", cmd, func(bill *models4splitus.BotBillReadModel) error {
		if err := requireRevision(*bill, cmd.ExpectedRevision); err != nil {
			return err
		}
		if bill.Status == models4splitus.BotBillStatusDeleted {
			return ErrBotBillState
		}
		if bill.GroupID == cmd.GroupID {
			return nil
		}
		bill.GroupID = cmd.GroupID
		bumpBill(bill, s.now())
		return nil
	})
}

func (s *BotService) LoadBillForCallback(ctx context.Context, cmd CallbackBillCommand) (models4splitus.BotBillReadModel, error) {
	ref, err := s.ResolveLegacyBill(ctx, cmd.ActorUserID, cmd.BillID)
	if err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	bill, err := s.ReadBill(ctx, cmd.ActorUserID, ref)
	if err != nil || cmd.GroupID == "" || bill.GroupID == cmd.GroupID {
		return bill, err
	}
	if cmd.OperationID == "" {
		return models4splitus.BotBillReadModel{}, errors.New("callback group assignment requires an operation ID")
	}
	return s.AssignGroup(ctx, AssignGroupCommand{OperationID: cmd.OperationID, ActorUserID: cmd.ActorUserID, GroupID: cmd.GroupID, Ref: ref, ExpectedRevision: bill.Revision})
}

func (s *BotService) UpsertSpaceMembers(ctx context.Context, cmd UpsertSpaceMembersCommand) (models4splitus.BotSpaceSummary, []models4splitus.BotBillMember, error) {
	if err := validateOperation(cmd.OperationID, cmd.ActorUserID); err != nil {
		return models4splitus.BotSpaceSummary{}, nil, err
	}
	if err := validateStorageID("spaceID", cmd.SpaceID); err != nil {
		return models4splitus.BotSpaceSummary{}, nil, err
	}
	for _, member := range cmd.Members {
		if err := validateMember(member); err != nil {
			return models4splitus.BotSpaceSummary{}, nil, err
		}
	}
	if err := s.authorize(ctx, cmd.ActorUserID, "space.members.upsert", models4splitus.BillRef{SpaceID: cmd.SpaceID}); err != nil {
		return models4splitus.BotSpaceSummary{}, nil, err
	}
	lease, err := s.gate.Enter(ctx, WriterSplitus, "space.members.upsert")
	if err != nil {
		return models4splitus.BotSpaceSummary{}, nil, err
	}
	defer releaseLease(ctx, lease)
	added := make([]models4splitus.BotBillMember, 0, len(cmd.Members))
	commandDigest, err := botCommandDigest("space.members.upsert", cmd)
	if err != nil {
		return models4splitus.BotSpaceSummary{}, nil, err
	}
	space, err := s.store.UpdateSpace(ctx, cmd.OperationID, commandDigest, cmd.SpaceID, func(space *models4splitus.BotSpaceSummary) error {
		seen := memberIDs(space.Members)
		for _, member := range cmd.Members {
			if !seen[member.MemberID] {
				space.Members = append(space.Members, member)
				added = append(added, member)
				seen[member.MemberID] = true
			}
		}
		return nil
	})
	return space, added, err
}

func (s *BotService) SetSpaceSettings(ctx context.Context, cmd SetSpaceSettingsCommand) (models4splitus.BotSpaceSummary, error) {
	if err := validateOperation(cmd.OperationID, cmd.ActorUserID); err != nil {
		return models4splitus.BotSpaceSummary{}, err
	}
	if err := validateStorageID("spaceID", cmd.SpaceID); err != nil {
		return models4splitus.BotSpaceSummary{}, err
	}
	if cmd.PrimaryCurrency != "" && !validCurrency(cmd.PrimaryCurrency) {
		return models4splitus.BotSpaceSummary{}, errors.New("primary currency must be empty or three uppercase letters")
	}
	if cmd.SplitMode != "" && !validSplitMode(cmd.SplitMode) {
		return models4splitus.BotSpaceSummary{}, errors.New("unknown Splitus split mode")
	}
	if err := s.authorize(ctx, cmd.ActorUserID, "space.settings.update", models4splitus.BillRef{SpaceID: cmd.SpaceID}); err != nil {
		return models4splitus.BotSpaceSummary{}, err
	}
	lease, err := s.gate.Enter(ctx, WriterSplitus, "space.settings.update")
	if err != nil {
		return models4splitus.BotSpaceSummary{}, err
	}
	defer releaseLease(ctx, lease)
	commandDigest, err := botCommandDigest("space.settings.update", cmd)
	if err != nil {
		return models4splitus.BotSpaceSummary{}, err
	}
	return s.store.UpdateSpace(ctx, cmd.OperationID, commandDigest, cmd.SpaceID, func(space *models4splitus.BotSpaceSummary) error {
		space.PrimaryCurrency = cmd.PrimaryCurrency
		space.SplitMode = cmd.SplitMode
		return nil
	})
}

func (s *BotService) ResolveLegacyBill(ctx context.Context, actorUserID, billID string) (models4splitus.BillRef, error) {
	if err := validateStorageID("actorUserID", actorUserID); err != nil {
		return models4splitus.BillRef{}, err
	}
	if err := validateStorageID("billID", billID); err != nil {
		return models4splitus.BillRef{}, err
	}
	ref, err := s.store.ResolveLegacyBill(ctx, billID)
	if err != nil {
		return models4splitus.BillRef{}, err
	}
	if err = s.authorize(ctx, actorUserID, "bill.resolve-legacy", ref); err != nil {
		return models4splitus.BillRef{}, err
	}
	return ref, nil
}

func (s *BotService) ReadBill(ctx context.Context, actorUserID string, ref models4splitus.BillRef) (models4splitus.BotBillReadModel, error) {
	if err := validateBillRef(ref); err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	if err := s.authorize(ctx, actorUserID, "bill.read", ref); err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	return s.store.Read(ctx, ref)
}

func (s *BotService) ListOutstandingForUser(ctx context.Context, actorUserID, spaceID, userID string) ([]models4splitus.BotBillSummary, error) {
	if err := validateStorageID("spaceID", spaceID); err != nil {
		return nil, err
	}
	if err := validateStorageID("userID", userID); err != nil {
		return nil, err
	}
	if err := s.authorize(ctx, actorUserID, "bill.list", models4splitus.BillRef{SpaceID: spaceID}); err != nil {
		return nil, err
	}
	return s.store.ListOutstandingForUser(ctx, spaceID, userID)
}

func (s *BotService) ListBillsForSpace(ctx context.Context, actorUserID, spaceID string) ([]models4splitus.BotBillSummary, error) {
	if err := validateStorageID("spaceID", spaceID); err != nil {
		return nil, err
	}
	if err := s.authorize(ctx, actorUserID, "bill.list", models4splitus.BillRef{SpaceID: spaceID}); err != nil {
		return nil, err
	}
	return s.store.ListBillsForSpace(ctx, spaceID)
}

func (s *BotService) ReadGroup(ctx context.Context, actorUserID, spaceID string) (models4splitus.BotGroupReadModel, error) {
	if err := validateStorageID("spaceID", spaceID); err != nil {
		return models4splitus.BotGroupReadModel{}, err
	}
	if err := s.authorize(ctx, actorUserID, "group.read", models4splitus.BillRef{SpaceID: spaceID}); err != nil {
		return models4splitus.BotGroupReadModel{}, err
	}
	return s.store.ReadGroup(ctx, spaceID)
}

func (s *BotService) ReadUserSummary(ctx context.Context, actorUserID, spaceID, userID string) (models4splitus.BotUserSummary, error) {
	if err := validateStorageID("spaceID", spaceID); err != nil {
		return models4splitus.BotUserSummary{}, err
	}
	if err := validateStorageID("userID", userID); err != nil {
		return models4splitus.BotUserSummary{}, err
	}
	if err := s.authorize(ctx, actorUserID, "user-summary.read", models4splitus.BillRef{SpaceID: spaceID}); err != nil {
		return models4splitus.BotUserSummary{}, err
	}
	return s.store.ReadUserSummary(ctx, spaceID, userID)
}

func (s *BotService) Settle(ctx context.Context, cmd SettleCommand) (models4splitus.BotSettlementReadModel, error) {
	if err := validateOperation(cmd.OperationID, cmd.ActorUserID); err != nil {
		return models4splitus.BotSettlementReadModel{}, err
	}
	if err := validateStorageID("spaceID", cmd.SpaceID); err != nil || cmd.FromMemberID == "" || cmd.ToMemberID == "" || cmd.FromMemberID == cmd.ToMemberID || cmd.AmountMinor <= 0 || !validCurrency(cmd.Currency) {
		return models4splitus.BotSettlementReadModel{}, errors.New("settlement requires a Space, different members, currency, and positive amount")
	}
	if err := s.authorize(ctx, cmd.ActorUserID, "settlement.create", models4splitus.BillRef{SpaceID: cmd.SpaceID}); err != nil {
		return models4splitus.BotSettlementReadModel{}, err
	}
	lease, err := s.gate.Enter(ctx, WriterSplitus, "settlement.create")
	if err != nil {
		return models4splitus.BotSettlementReadModel{}, err
	}
	defer releaseLease(ctx, lease)
	settlement, err := s.settlements.Settle(ctx, cmd)
	if err != nil {
		return models4splitus.BotSettlementReadModel{}, err
	}
	commandDigest, err := botCommandDigest("settlement.create", cmd)
	if err != nil {
		return models4splitus.BotSettlementReadModel{}, err
	}
	return s.store.SaveSettlement(ctx, cmd.OperationID, commandDigest, settlement)
}

func (s *BotService) ListSettlements(ctx context.Context, spaceID, actorUserID string) ([]models4splitus.BotSettlementReadModel, error) {
	if err := validateStorageID("spaceID", spaceID); err != nil {
		return nil, err
	}
	if err := validateStorageID("actorUserID", actorUserID); err != nil {
		return nil, err
	}
	if err := s.authorize(ctx, actorUserID, "settlement.list", models4splitus.BillRef{SpaceID: spaceID}); err != nil {
		return nil, err
	}
	return s.store.ListSettlements(ctx, spaceID, actorUserID)
}

func (s *BotService) SearchInline(ctx context.Context, actorUserID, spaceID, query string, limit int) ([]models4splitus.BotBillSummary, error) {
	if err := validateStorageID("actorUserID", actorUserID); err != nil {
		return nil, err
	}
	if err := validateStorageID("spaceID", spaceID); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 50 {
		return nil, errors.New("inline result limit must be between 1 and 50")
	}
	if err := s.authorize(ctx, actorUserID, "inline.search", models4splitus.BillRef{SpaceID: spaceID}); err != nil {
		return nil, err
	}
	return s.store.SearchInline(ctx, actorUserID, spaceID, query, limit)
}

func (s *BotService) BindChat(ctx context.Context, cmd BindChatCommand) (models4splitus.BotChatBinding, error) {
	if err := validateOperation(cmd.OperationID, cmd.ActorUserID); err != nil {
		return models4splitus.BotChatBinding{}, err
	}
	if err := validateStorageID("spaceID", cmd.Binding.SpaceID); err != nil || cmd.Binding.ChatID == 0 {
		return models4splitus.BotChatBinding{}, errors.New("chat binding requires Space and chat IDs")
	}
	if err := s.authorize(ctx, cmd.ActorUserID, "chat.bind", models4splitus.BillRef{SpaceID: cmd.Binding.SpaceID}); err != nil {
		return models4splitus.BotChatBinding{}, err
	}
	lease, err := s.gate.Enter(ctx, WriterSplitus, "chat.bind")
	if err != nil {
		return models4splitus.BotChatBinding{}, err
	}
	defer releaseLease(ctx, lease)
	return s.store.BindChat(ctx, cmd.OperationID, cmd.Binding)
}

func (s *BotService) updateDraft(ctx context.Context, operationID, actorUserID string, ref models4splitus.BillRef, expectedRevision int64, operation string, command any, update func(*models4splitus.BotBillReadModel) error) (models4splitus.BotBillReadModel, error) {
	return s.updateDraftConditional(ctx, operationID, actorUserID, ref, expectedRevision, operation, command, func(bill *models4splitus.BotBillReadModel) (bool, error) {
		if err := update(bill); err != nil {
			return false, err
		}
		return true, nil
	})
}

func (s *BotService) updateDraftConditional(ctx context.Context, operationID, actorUserID string, ref models4splitus.BillRef, expectedRevision int64, operation string, command any, update func(*models4splitus.BotBillReadModel) (bool, error)) (models4splitus.BotBillReadModel, error) {
	return s.updateAny(ctx, operationID, actorUserID, ref, operation, command, func(bill *models4splitus.BotBillReadModel) error {
		if err := requireRevision(*bill, expectedRevision); err != nil {
			return err
		}
		if bill.Status != models4splitus.BotBillStatusDraft {
			return ErrBotBillState
		}
		changed, err := update(bill)
		if err != nil {
			return err
		}
		if changed {
			bumpBill(bill, s.now())
		}
		return nil
	})
}

func (s *BotService) updateAny(ctx context.Context, operationID, actorUserID string, ref models4splitus.BillRef, operation string, command any, update func(*models4splitus.BotBillReadModel) error) (models4splitus.BotBillReadModel, error) {
	if err := validateOperation(operationID, actorUserID); err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	if err := validateBillRef(ref); err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	if err := s.authorize(ctx, actorUserID, operation, ref); err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	lease, err := s.gate.Enter(ctx, WriterSplitus, operation)
	if err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	defer releaseLease(ctx, lease)
	commandDigest, err := botCommandDigest(operation, command)
	if err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	return s.store.Update(ctx, operationID, commandDigest, ref, update)
}

func (s *BotService) authorize(ctx context.Context, actorUserID, action string, ref models4splitus.BillRef) error {
	if err := validateStorageID("actorUserID", actorUserID); err != nil {
		return err
	}
	if err := s.authorizer.AuthorizeBotAccess(ctx, BotAuthorizationRequest{ActorUserID: actorUserID, Action: action, Ref: ref}); err != nil {
		return fmt.Errorf("%w: %v", ErrUnauthorized, err)
	}
	return nil
}

func validateOperation(operationID, actorUserID string) error {
	if err := validateStorageID("operationID", operationID); err != nil {
		return err
	}
	return validateStorageID("actorUserID", actorUserID)
}

func validateBillRef(ref models4splitus.BillRef) error {
	if err := validateStorageID("spaceID", ref.SpaceID); err != nil {
		return err
	}
	return validateStorageID("billID", ref.BillID)
}

func validateMember(member models4splitus.BotBillMember) error {
	if err := validateStorageID("memberID", member.MemberID); err != nil {
		return err
	}
	if member.UserID == "" && member.ContactID == "" {
		return errors.New("participant requires userID or contactID")
	}
	if member.Shares < 0 || member.PaidMinor < 0 || member.OwesMinor < 0 {
		return errors.New("participant shares and amounts must be non-negative")
	}
	return nil
}

func requireRevision(bill models4splitus.BotBillReadModel, expected int64) error {
	if expected <= 0 || bill.Revision != expected {
		return ErrRevisionConflict
	}
	return nil
}

func bumpBill(bill *models4splitus.BotBillReadModel, now time.Time) {
	bill.Revision++
	bill.UpdatedAt = now.UTC()
}

func validCurrency(currency string) bool {
	return len(currency) == 3 && currency[0] >= 'A' && currency[0] <= 'Z' && currency[1] >= 'A' && currency[1] <= 'Z' && currency[2] >= 'A' && currency[2] <= 'Z'
}

func validSplitMode(mode models4splitus.BotSplitMode) bool {
	switch mode {
	case models4splitus.BotSplitModeEqually, models4splitus.BotSplitModeExactAmount, models4splitus.BotSplitModePercentage, models4splitus.BotSplitModeShares:
		return true
	default:
		return false
	}
}

func memberIDs(members []models4splitus.BotBillMember) map[string]bool {
	result := make(map[string]bool, len(members))
	for _, member := range members {
		result[member.MemberID] = true
	}
	return result
}

func inlineBillID(operationID string) string {
	return "inline-" + opaqueDigest(operationID)
}

func botCommandDigest(operation string, command any) (string, error) {
	encoded, err := json.Marshal(struct {
		Operation string `json:"operation"`
		Command   any    `json:"command"`
	}{Operation: operation, Command: command})
	if err != nil {
		return "", fmt.Errorf("encode Splitus bot command: %w", err)
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:]), nil
}

func releaseLease(ctx context.Context, lease WriterLease) {
	_ = lease.Release(ctx)
}
