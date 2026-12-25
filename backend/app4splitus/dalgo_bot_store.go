package app4splitus

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/sneat-core-modules/spaceus/dbo4spaceus"
	"github.com/sneat-co/sneat-go-core/coretypes"
	"github.com/sneat-co/splitus/backend/models4splitus"
)

const (
	botBillWorkflowsCollection  = "botBillWorkflows"
	botSpaceSummariesCollection = "botSpaceSummaries"
	botSettlementsCollection    = "botSettlements"
	botChatBindingsCollection   = "botChatBindings"
	botSettlementOpsCollection  = "botSettlementOperations"
	botWorkflowOperations       = "operations"
	botSpaceSummaryDocument     = "current"
	botChatBindingDocument      = "current"
)

// DalgoBotBillStore persists Telegram workflow state beside the canonical
// Splitus extension. The records in botBillWorkflows are command state and a
// read projection; finalized financial authority is written separately through
// FinalizedBillPoster into the canonical bills/allocationRevisions/postingIntents
// aggregate consumed by Splitus.app.
type DalgoBotBillStore struct {
	db  dal.DB
	now func() time.Time
}

// botOperation is the durable receipt of one applied command. Replaying the
// same operation ID returns Result instead of applying the command again.
type botOperation[T any] struct {
	CommandDigest string    `firestore:"commandDigest"`
	Result        T         `firestore:"result"`
	CreatedAt     time.Time `firestore:"createdAt"`
}

// runBotOperation applies a command at most once per opRef: a replay with the
// same digest returns the stored result and any other reuse is a conflict.
// apply runs inside the transaction and may run again if it is retried.
func runBotOperation[T any](ctx context.Context, s *DalgoBotBillStore, opRef *record.Key, commandDigest string, sameTarget func(T) bool, apply func(context.Context, dal.ReadwriteTransaction) (T, error)) (result T, err error) {
	err = s.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		var operation botOperation[T]
		found, err := readRecord(ctx, tx, opRef, &operation)
		if err != nil {
			return err
		}
		if found {
			if operation.CommandDigest != commandDigest || !sameTarget(operation.Result) {
				return ErrOperationConflict
			}
			result = operation.Result
			return nil
		}
		if result, err = apply(ctx, tx); err != nil {
			return err
		}
		return tx.Insert(ctx, record.NewRecordWithData(opRef, &botOperation[T]{CommandDigest: commandDigest, Result: result, CreatedAt: s.now().UTC()}))
	})
	return result, err
}

var _ BotBillStore = (*DalgoBotBillStore)(nil)

func NewDalgoBotBillStore(db dal.DB) (*DalgoBotBillStore, error) {
	if db == nil {
		return nil, errors.New("DALgo database is required")
	}
	return &DalgoBotBillStore{db: db, now: storageNow}, nil
}

func (s *DalgoBotBillStore) Create(ctx context.Context, operationID, commandDigest string, bill models4splitus.BotBillReadModel) (result models4splitus.BotBillReadModel, err error) {
	if err = validateOperation(operationID, bill.CreatorUserID); err != nil {
		return result, err
	}
	if err = validateStoredBotBill(bill); err != nil {
		return result, err
	}
	if err = validateCommandDigest(commandDigest); err != nil {
		return result, err
	}
	billRef := s.billRef(bill.Ref)
	opRef := record.NewKeyWithParentAndID(billRef, botWorkflowOperations, operationID)
	return runBotOperation(ctx, s, opRef, commandDigest,
		func(stored models4splitus.BotBillReadModel) bool { return stored.Ref == bill.Ref },
		func(ctx context.Context, tx dal.ReadwriteTransaction) (models4splitus.BotBillReadModel, error) {
			created := cloneBotBill(bill)
			err := insertNewRecord(ctx, tx, billRef, &created)
			return created, err
		})
}

func (s *DalgoBotBillStore) Read(ctx context.Context, ref models4splitus.BillRef) (models4splitus.BotBillReadModel, error) {
	if err := validateStorageRef(ref); err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	return readStoredBill(ctx, s.db, s.billRef(ref), ref)
}

// readStoredBill reads a bill and rejects a stored state that is not valid or
// does not belong to ref.
func readStoredBill(ctx context.Context, session dal.ReadSession, key *record.Key, ref models4splitus.BillRef) (models4splitus.BotBillReadModel, error) {
	var bill models4splitus.BotBillReadModel
	found, err := readRecord(ctx, session, key, &bill)
	if err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	if !found {
		return models4splitus.BotBillReadModel{}, ErrBotBillNotFound
	}
	if bill.Ref != ref || validateStoredBotBill(bill) != nil {
		return models4splitus.BotBillReadModel{}, ErrBotBillState
	}
	return bill, nil
}

func (s *DalgoBotBillStore) Update(ctx context.Context, operationID, commandDigest string, ref models4splitus.BillRef, update func(*models4splitus.BotBillReadModel) error) (result models4splitus.BotBillReadModel, err error) {
	if err = validateStorageID("operationID", operationID); err != nil {
		return result, err
	}
	if err = validateCommandDigest(commandDigest); err != nil {
		return result, err
	}
	if err = validateStorageRef(ref); err != nil {
		return result, err
	}
	if update == nil {
		return result, errors.New("splitus bot update is required")
	}
	billRef := s.billRef(ref)
	opRef := record.NewKeyWithParentAndID(billRef, botWorkflowOperations, operationID)
	return runBotOperation(ctx, s, opRef, commandDigest,
		func(stored models4splitus.BotBillReadModel) bool { return stored.Ref == ref },
		func(ctx context.Context, tx dal.ReadwriteTransaction) (models4splitus.BotBillReadModel, error) {
			current, err := readStoredBill(ctx, tx, billRef, ref)
			if err != nil {
				return models4splitus.BotBillReadModel{}, err
			}
			beforeRevision := current.Revision
			if err = update(&current); err != nil {
				return models4splitus.BotBillReadModel{}, err
			}
			if current.Ref != ref || current.Revision < beforeRevision || validateStoredBotBill(current) != nil {
				return models4splitus.BotBillReadModel{}, ErrBotBillState
			}
			updated := cloneBotBill(current)
			err = tx.Set(ctx, record.NewRecordWithData(billRef, &updated))
			return updated, err
		})
}

func (s *DalgoBotBillStore) ResolveLegacyBill(ctx context.Context, billID string) (models4splitus.BillRef, error) {
	if err := validateStorageID("billID", billID); err != nil {
		return models4splitus.BillRef{}, err
	}
	collection := dal.NewCollectionGroupRef(botBillWorkflowsCollection, "")
	query := dal.From(collection).NewQuery().SelectIntoRecord(func() record.Record {
		return record.NewRecordWithIncompleteKey(botBillWorkflowsCollection, reflect.String, new(models4splitus.BotBillReadModel))
	})
	records, err := dal.ExecuteQueryAndReadAllToRecords(ctx, query, s.db)
	if err != nil {
		return models4splitus.BillRef{}, err
	}
	var found []models4splitus.BillRef
	for _, rec := range records {
		bill := rec.Data().(*models4splitus.BotBillReadModel)
		if bill.Ref.BillID == billID {
			found = append(found, bill.Ref)
		}
	}
	if len(found) == 0 {
		return models4splitus.BillRef{}, ErrBotBillNotFound
	}
	if len(found) != 1 {
		return models4splitus.BillRef{}, fmt.Errorf("%w: legacy bill ID is ambiguous", ErrBotBillState)
	}
	return found[0], nil
}

func (s *DalgoBotBillStore) ListOutstandingForUser(ctx context.Context, spaceID, userID string) ([]models4splitus.BotBillSummary, error) {
	bills, err := s.readSpaceBills(ctx, spaceID)
	if err != nil {
		return nil, err
	}
	result := make([]models4splitus.BotBillSummary, 0, len(bills))
	for _, bill := range bills {
		if bill.Status == models4splitus.BotBillStatusOutstanding && botBillHasUser(bill, userID) {
			result = append(result, summarizeBotBill(bill))
		}
	}
	sortBotBillSummaries(result)
	return result, nil
}

func (s *DalgoBotBillStore) ListBillsForSpace(ctx context.Context, spaceID string) ([]models4splitus.BotBillSummary, error) {
	bills, err := s.readSpaceBills(ctx, spaceID)
	if err != nil {
		return nil, err
	}
	result := make([]models4splitus.BotBillSummary, 0, len(bills))
	for _, bill := range bills {
		if bill.Status != models4splitus.BotBillStatusDeleted {
			result = append(result, summarizeBotBill(bill))
		}
	}
	sortBotBillSummaries(result)
	return result, nil
}

func (s *DalgoBotBillStore) ReadGroup(ctx context.Context, spaceID string) (models4splitus.BotGroupReadModel, error) {
	if err := validateSpaceID(spaceID); err != nil {
		return models4splitus.BotGroupReadModel{}, err
	}
	space, err := s.readSpace(ctx, s.db, spaceID)
	if err != nil {
		return models4splitus.BotGroupReadModel{}, err
	}
	outstanding, err := s.ListBillsForSpace(ctx, spaceID)
	if err != nil {
		return models4splitus.BotGroupReadModel{}, err
	}
	space.Outstanding = space.Outstanding[:0]
	for _, bill := range outstanding {
		if bill.Status == models4splitus.BotBillStatusOutstanding {
			space.Outstanding = append(space.Outstanding, bill)
		}
	}
	group := models4splitus.BotGroupReadModel{Space: space}
	_, err = readRecord(ctx, s.db, s.chatRef(spaceID), &group.Chat)
	return group, err
}

func (s *DalgoBotBillStore) ReadUserSummary(ctx context.Context, spaceID, userID string) (models4splitus.BotUserSummary, error) {
	if err := validateStorageID("userID", userID); err != nil {
		return models4splitus.BotUserSummary{}, err
	}
	bills, err := s.readSpaceBills(ctx, spaceID)
	if err != nil {
		return models4splitus.BotUserSummary{}, err
	}
	result := models4splitus.BotUserSummary{UserID: userID, Balances: map[string]int64{}}
	for _, bill := range bills {
		if bill.Status != models4splitus.BotBillStatusOutstanding {
			continue
		}
		for i, member := range bill.Members {
			if member.UserID == userID {
				result.Outstanding = append(result.Outstanding, summarizeBotBill(bill))
				delta := member.PaidMinor - outstandingOwedMinor(bill, i) // both are non-negative
				result.Balances[bill.Currency], err = checkedAddInt64(result.Balances[bill.Currency], delta)
				if err != nil {
					return models4splitus.BotUserSummary{}, err
				}
				break
			}
		}
	}
	sortBotBillSummaries(result.Outstanding)
	return result, nil
}

// outstandingOwedMinor is what a member owes on a finalized bill: the amount
// that posting the bill allocates to them. Only exact-amount bills record it on
// the member. A bill whose split cannot be allocated keeps the recorded amount.
func outstandingOwedMinor(bill models4splitus.BotBillReadModel, memberIndex int) int64 {
	owed, err := botOwedAllocations(bill)
	if err != nil {
		return bill.Members[memberIndex].OwesMinor
	}
	return owed[memberIndex]
}

func (s *DalgoBotBillStore) UpdateSpace(ctx context.Context, operationID, commandDigest, spaceID string, update func(*models4splitus.BotSpaceSummary) error) (result models4splitus.BotSpaceSummary, err error) {
	if err = validateStorageID("operationID", operationID); err != nil {
		return result, err
	}
	if err = validateCommandDigest(commandDigest); err != nil {
		return result, err
	}
	if err = validateSpaceID(spaceID); err != nil {
		return result, err
	}
	if update == nil {
		return result, errors.New("space update is required")
	}
	spaceRef := s.spaceRef(spaceID)
	opRef := record.NewKeyWithParentAndID(spaceRef, botWorkflowOperations, operationID)
	return runBotOperation(ctx, s, opRef, commandDigest,
		func(stored models4splitus.BotSpaceSummary) bool { return stored.SpaceID == spaceID },
		func(ctx context.Context, tx dal.ReadwriteTransaction) (models4splitus.BotSpaceSummary, error) {
			space, err := s.readSpace(ctx, tx, spaceID)
			if err != nil {
				return models4splitus.BotSpaceSummary{}, err
			}
			if err = update(&space); err != nil {
				return models4splitus.BotSpaceSummary{}, err
			}
			updated := cloneBotSpace(space)
			err = tx.Set(ctx, record.NewRecordWithData(spaceRef, &updated))
			return updated, err
		})
}

func (s *DalgoBotBillStore) SaveSettlement(ctx context.Context, operationID, commandDigest string, settlement models4splitus.BotSettlementReadModel) (result models4splitus.BotSettlementReadModel, err error) {
	if err = validateStorageID("operationID", operationID); err != nil {
		return result, err
	}
	if err = validateStoredSettlement(settlement); err != nil {
		return result, err
	}
	if err = validateCommandDigest(commandDigest); err != nil {
		return result, err
	}
	settlementRef := s.settlementRef(settlement.SpaceID, settlement.SettlementID)
	opRef := record.NewKeyWithParentAndID(s.extensionRef(settlement.SpaceID), botSettlementOpsCollection, operationID)
	return runBotOperation(ctx, s, opRef, commandDigest,
		func(stored models4splitus.BotSettlementReadModel) bool {
			return stored.SettlementID == settlement.SettlementID
		},
		func(ctx context.Context, tx dal.ReadwriteTransaction) (models4splitus.BotSettlementReadModel, error) {
			saved := cloneBotSettlement(settlement)
			err := insertNewRecord(ctx, tx, settlementRef, &saved)
			return saved, err
		})
}

func (s *DalgoBotBillStore) ListSettlements(ctx context.Context, spaceID, _ string) ([]models4splitus.BotSettlementReadModel, error) {
	if err := validateSpaceID(spaceID); err != nil {
		return nil, err
	}
	records, err := s.readCollection(ctx, spaceID, botSettlementsCollection, func() record.Record {
		return record.NewRecordWithIncompleteKey(botSettlementsCollection, reflect.String, new(models4splitus.BotSettlementReadModel))
	})
	if err != nil {
		return nil, err
	}
	result := make([]models4splitus.BotSettlementReadModel, 0)
	for _, rec := range records {
		settlement := *rec.Data().(*models4splitus.BotSettlementReadModel)
		if err = validateStoredSettlement(settlement); err != nil || settlement.SpaceID != spaceID {
			return nil, ErrBotBillState
		}
		result = append(result, cloneBotSettlement(settlement))
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].CreatedAt.Equal(result[j].CreatedAt) {
			return result[i].SettlementID < result[j].SettlementID
		}
		return result[i].CreatedAt.After(result[j].CreatedAt)
	})
	return result, nil
}

func (s *DalgoBotBillStore) SearchInline(ctx context.Context, actorUserID, spaceID, query string, limit int) ([]models4splitus.BotBillSummary, error) {
	bills, err := s.readSpaceBills(ctx, spaceID)
	if err != nil {
		return nil, err
	}
	query = strings.ToLower(strings.TrimSpace(query))
	result := make([]models4splitus.BotBillSummary, 0, limit)
	for _, bill := range bills {
		if bill.Status == models4splitus.BotBillStatusDeleted || !botBillHasUser(bill, actorUserID) || query != "" && !strings.Contains(strings.ToLower(bill.Title), query) {
			continue
		}
		result = append(result, summarizeBotBill(bill))
	}
	sortBotBillSummaries(result)
	if len(result) > limit {
		result = result[:limit]
	}
	return result, nil
}

func (s *DalgoBotBillStore) BindChat(ctx context.Context, operationID string, binding models4splitus.BotChatBinding) (result models4splitus.BotChatBinding, err error) {
	if err = validateStorageID("operationID", operationID); err != nil {
		return result, err
	}
	if err = validateSpaceID(binding.SpaceID); err != nil || binding.ChatID == 0 {
		return result, errors.New("chat binding requires Space and chat IDs")
	}
	chatRef := s.chatRef(binding.SpaceID)
	opRef := record.NewKeyWithParentAndID(chatRef, botWorkflowOperations, operationID)
	return runBotOperation(ctx, s, opRef, botCommandDigest("chat.bind", binding),
		func(stored models4splitus.BotChatBinding) bool { return stored.SpaceID == binding.SpaceID },
		func(ctx context.Context, tx dal.ReadwriteTransaction) (models4splitus.BotChatBinding, error) {
			bound := binding
			err := tx.Set(ctx, record.NewRecordWithData(chatRef, &bound))
			return bound, err
		})
}

// readSpace returns an empty summary for a Space that has no stored one yet.
func (s *DalgoBotBillStore) readSpace(ctx context.Context, session dal.ReadSession, spaceID string) (models4splitus.BotSpaceSummary, error) {
	result := models4splitus.BotSpaceSummary{SpaceID: spaceID}
	if _, err := readRecord(ctx, session, s.spaceRef(spaceID), &result); err != nil {
		return models4splitus.BotSpaceSummary{}, err
	}
	if result.SpaceID != spaceID {
		return models4splitus.BotSpaceSummary{}, ErrBotBillState
	}
	return result, nil
}

func (s *DalgoBotBillStore) readSpaceBills(ctx context.Context, spaceID string) ([]models4splitus.BotBillReadModel, error) {
	if err := validateSpaceID(spaceID); err != nil {
		return nil, err
	}
	records, err := s.readCollection(ctx, spaceID, botBillWorkflowsCollection, func() record.Record {
		return record.NewRecordWithIncompleteKey(botBillWorkflowsCollection, reflect.String, new(models4splitus.BotBillReadModel))
	})
	if err != nil {
		return nil, err
	}
	result := make([]models4splitus.BotBillReadModel, 0)
	for _, rec := range records {
		bill := *rec.Data().(*models4splitus.BotBillReadModel)
		if err = validateStoredBotBill(bill); err != nil || bill.Ref.SpaceID != spaceID || bill.Ref.BillID != rec.Key().ID {
			return nil, ErrBotBillState
		}
		result = append(result, cloneBotBill(bill))
	}
	return result, nil
}

func (s *DalgoBotBillStore) extensionRef(spaceID string) *record.Key {
	return dbo4spaceus.NewSpaceModuleKey(coretypes.SpaceID(spaceID), coretypes.ExtID("splitus"))
}

func (s *DalgoBotBillStore) billRef(ref models4splitus.BillRef) *record.Key {
	return record.NewKeyWithParentAndID(s.extensionRef(ref.SpaceID), botBillWorkflowsCollection, ref.BillID)
}

func (s *DalgoBotBillStore) spaceRef(spaceID string) *record.Key {
	return record.NewKeyWithParentAndID(s.extensionRef(spaceID), botSpaceSummariesCollection, botSpaceSummaryDocument)
}

func (s *DalgoBotBillStore) settlementRef(spaceID, settlementID string) *record.Key {
	return record.NewKeyWithParentAndID(s.extensionRef(spaceID), botSettlementsCollection, settlementID)
}

func (s *DalgoBotBillStore) chatRef(spaceID string) *record.Key {
	return record.NewKeyWithParentAndID(s.extensionRef(spaceID), botChatBindingsCollection, botChatBindingDocument)
}

func (s *DalgoBotBillStore) readCollection(ctx context.Context, spaceID, collection string, factory func() record.Record) ([]record.Record, error) {
	query := dal.From(dal.NewCollectionRef(collection, "", s.extensionRef(spaceID))).NewQuery().SelectIntoRecord(factory)
	return dal.ExecuteQueryAndReadAllToRecords(ctx, query, s.db)
}

func readRecord(ctx context.Context, session dal.ReadSession, key *record.Key, data any) (bool, error) {
	rec := record.NewRecordWithData(key, data)
	if err := session.Get(ctx, rec); err != nil {
		if record.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// insertNewRecord inserts a record whose ID must not be taken by an earlier
// operation.
func insertNewRecord(ctx context.Context, tx dal.ReadwriteTransaction, key *record.Key, data any) error {
	exists, err := tx.Exists(ctx, key)
	if err != nil {
		return err
	}
	if exists {
		return ErrOperationConflict
	}
	return tx.Insert(ctx, record.NewRecordWithData(key, data))
}

func validateCommandDigest(digest string) error {
	if len(digest) != 64 {
		return errors.New("splitus command digest must be a SHA-256 hex string")
	}
	for _, c := range digest {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return errors.New("splitus command digest must be lowercase hexadecimal")
		}
	}
	return nil
}

// validateStorageRef checks an identity before it becomes a storage key: building
// a key from a malformed Space ID panics.
func validateStorageRef(ref models4splitus.BillRef) error {
	if err := validateSpaceID(ref.SpaceID); err != nil {
		return err
	}
	return validateStorageID("billID", ref.BillID)
}

func validateStoredBotBill(bill models4splitus.BotBillReadModel) error {
	if err := validateStorageRef(bill.Ref); err != nil {
		return err
	}
	if bill.Revision <= 0 || bill.TotalMinor <= 0 || bill.CreatorUserID == "" || bill.CreatedAt.IsZero() || bill.UpdatedAt.IsZero() || bill.UpdatedAt.Before(bill.CreatedAt) {
		return ErrBotBillState
	}
	if bill.Status != models4splitus.BotBillStatusDraft && bill.Status != models4splitus.BotBillStatusOutstanding && bill.Status != models4splitus.BotBillStatusSettled && bill.Status != models4splitus.BotBillStatusDeleted {
		return ErrBotBillState
	}
	if !validSplitMode(bill.SplitMode) {
		return ErrBotBillState
	}
	for _, member := range bill.Members {
		if err := validateMember(member); err != nil {
			return err
		}
	}
	return nil
}

func validateStoredSettlement(settlement models4splitus.BotSettlementReadModel) error {
	if err := validateStorageID("settlementID", settlement.SettlementID); err != nil {
		return err
	}
	if err := validateSpaceID(settlement.SpaceID); err != nil {
		return err
	}
	if settlement.FromMemberID == "" || settlement.ToMemberID == "" || settlement.FromMemberID == settlement.ToMemberID || settlement.AmountMinor <= 0 || !validCurrency(settlement.Currency) || settlement.CreatedAt.IsZero() {
		return ErrBotBillState
	}
	return nil
}

func summarizeBotBill(bill models4splitus.BotBillReadModel) models4splitus.BotBillSummary {
	return models4splitus.BotBillSummary{Ref: bill.Ref, Title: bill.Title, Currency: bill.Currency, TotalMinor: bill.TotalMinor, Status: bill.Status}
}

func sortBotBillSummaries(values []models4splitus.BotBillSummary) {
	sort.Slice(values, func(i, j int) bool {
		if values[i].Title == values[j].Title {
			return values[i].Ref.BillID < values[j].Ref.BillID
		}
		return values[i].Title < values[j].Title
	})
}

func botBillHasUser(bill models4splitus.BotBillReadModel, userID string) bool {
	for _, member := range bill.Members {
		if member.UserID == userID {
			return true
		}
	}
	return false
}

func cloneBotBill(value models4splitus.BotBillReadModel) models4splitus.BotBillReadModel {
	value.Members = append([]models4splitus.BotBillMember(nil), value.Members...)
	value.Comments = append([]string(nil), value.Comments...)
	value.TelegramMessageIDs = append([]string(nil), value.TelegramMessageIDs...)
	value.TelegramInlineIDs = append([]string(nil), value.TelegramInlineIDs...)
	value.DebtusBillIDs = append([]string(nil), value.DebtusBillIDs...)
	value.ReturnChain = append([]string(nil), value.ReturnChain...)
	return value
}

func cloneBotSpace(value models4splitus.BotSpaceSummary) models4splitus.BotSpaceSummary {
	value.Members = append([]models4splitus.BotBillMember(nil), value.Members...)
	value.Outstanding = append([]models4splitus.BotBillSummary(nil), value.Outstanding...)
	return value
}

func cloneBotSettlement(value models4splitus.BotSettlementReadModel) models4splitus.BotSettlementReadModel {
	value.BillIDs = append([]string(nil), value.BillIDs...)
	return value
}
