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

type botBillOperation struct {
	CommandDigest string                          `firestore:"commandDigest"`
	Result        models4splitus.BotBillReadModel `firestore:"result"`
	CreatedAt     time.Time                       `firestore:"createdAt"`
}

type botSpaceOperation struct {
	CommandDigest string                         `firestore:"commandDigest"`
	Result        models4splitus.BotSpaceSummary `firestore:"result"`
	CreatedAt     time.Time                      `firestore:"createdAt"`
}

type botSettlementOperation struct {
	CommandDigest string                                `firestore:"commandDigest"`
	Result        models4splitus.BotSettlementReadModel `firestore:"result"`
	CreatedAt     time.Time                             `firestore:"createdAt"`
}

type botChatOperation struct {
	CommandDigest string                        `firestore:"commandDigest"`
	Result        models4splitus.BotChatBinding `firestore:"result"`
	CreatedAt     time.Time                     `firestore:"createdAt"`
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
	err = s.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		operation, found, readErr := readBotBillOperation(ctx, tx, opRef)
		if readErr != nil {
			return readErr
		}
		if found {
			if operation.CommandDigest != commandDigest || operation.Result.Ref != bill.Ref {
				return ErrOperationConflict
			}
			result = operation.Result
			return nil
		}
		var existing models4splitus.BotBillReadModel
		if found, getErr := readRecord(ctx, tx, billRef, &existing); getErr != nil {
			return getErr
		} else if found {
			return ErrOperationConflict
		}
		result = cloneBotBill(bill)
		if err := tx.Insert(ctx, record.NewRecordWithData(billRef, &result)); err != nil {
			return err
		}
		operationRecord := botBillOperation{CommandDigest: commandDigest, Result: result, CreatedAt: s.now().UTC()}
		return tx.Insert(ctx, record.NewRecordWithData(opRef, &operationRecord))
	})
	return result, err
}

func (s *DalgoBotBillStore) Read(ctx context.Context, ref models4splitus.BillRef) (models4splitus.BotBillReadModel, error) {
	if err := validateBillRef(ref); err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	var bill models4splitus.BotBillReadModel
	found, err := readRecord(ctx, s.db, s.billRef(ref), &bill)
	if !found && err == nil {
		return models4splitus.BotBillReadModel{}, ErrBotBillNotFound
	}
	if err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	if err = validateStoredBotBill(bill); err != nil || bill.Ref != ref {
		return models4splitus.BotBillReadModel{}, ErrBotBillState
	}
	return cloneBotBill(bill), nil
}

func (s *DalgoBotBillStore) Update(ctx context.Context, operationID, commandDigest string, ref models4splitus.BillRef, update func(*models4splitus.BotBillReadModel) error) (result models4splitus.BotBillReadModel, err error) {
	if err = validateStorageID("operationID", operationID); err != nil {
		return result, err
	}
	if err = validateCommandDigest(commandDigest); err != nil {
		return result, err
	}
	if err = validateBillRef(ref); err != nil {
		return result, err
	}
	if update == nil {
		return result, errors.New("splitus bot update is required")
	}
	billRef := s.billRef(ref)
	opRef := record.NewKeyWithParentAndID(billRef, botWorkflowOperations, operationID)
	err = s.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		operation, found, readErr := readBotBillOperation(ctx, tx, opRef)
		if readErr != nil {
			return readErr
		}
		if found {
			if operation.CommandDigest != commandDigest || operation.Result.Ref != ref {
				return ErrOperationConflict
			}
			result = operation.Result
			return nil
		}
		var current models4splitus.BotBillReadModel
		found, getErr := readRecord(ctx, tx, billRef, &current)
		if !found && getErr == nil {
			return ErrBotBillNotFound
		}
		if getErr != nil {
			return getErr
		}
		if current.Ref != ref || validateStoredBotBill(current) != nil {
			return ErrBotBillState
		}
		beforeRevision := current.Revision
		if updateErr := update(&current); updateErr != nil {
			return updateErr
		}
		if current.Ref != ref || current.Revision < beforeRevision || validateStoredBotBill(current) != nil {
			return ErrBotBillState
		}
		result = cloneBotBill(current)
		if err := tx.Set(ctx, record.NewRecordWithData(billRef, &result)); err != nil {
			return err
		}
		operationRecord := botBillOperation{CommandDigest: commandDigest, Result: result, CreatedAt: s.now().UTC()}
		return tx.Insert(ctx, record.NewRecordWithData(opRef, &operationRecord))
	})
	return result, err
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
		if bill.Status != models4splitus.BotBillStatusOutstanding || !botBillHasUser(bill, userID) {
			continue
		}
		result = append(result, summarizeBotBill(bill))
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
	space, err := s.readSpace(ctx, spaceID)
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
		for _, member := range bill.Members {
			if member.UserID == userID {
				result.Outstanding = append(result.Outstanding, summarizeBotBill(bill))
				delta, err := checkedSubInt64(member.PaidMinor, member.OwesMinor)
				if err != nil {
					return models4splitus.BotUserSummary{}, err
				}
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

func (s *DalgoBotBillStore) UpdateSpace(ctx context.Context, operationID, commandDigest, spaceID string, update func(*models4splitus.BotSpaceSummary) error) (result models4splitus.BotSpaceSummary, err error) {
	if err = validateStorageID("operationID", operationID); err != nil {
		return result, err
	}
	if err = validateCommandDigest(commandDigest); err != nil {
		return result, err
	}
	if err = validateStorageID("spaceID", spaceID); err != nil {
		return result, err
	}
	if update == nil {
		return result, errors.New("space update is required")
	}
	spaceRef := s.spaceRef(spaceID)
	opRef := record.NewKeyWithParentAndID(spaceRef, botWorkflowOperations, operationID)
	err = s.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		operation, found, readErr := readBotSpaceOperation(ctx, tx, opRef)
		if readErr != nil {
			return readErr
		}
		if found {
			if operation.CommandDigest != commandDigest || operation.Result.SpaceID != spaceID {
				return ErrOperationConflict
			}
			result = operation.Result
			return nil
		}
		space := models4splitus.BotSpaceSummary{SpaceID: spaceID}
		_, getErr := readRecord(ctx, tx, spaceRef, &space)
		if getErr != nil {
			return getErr
		}
		if space.SpaceID != spaceID {
			return ErrBotBillState
		}
		if updateErr := update(&space); updateErr != nil {
			return updateErr
		}
		result = cloneBotSpace(space)
		if err := tx.Set(ctx, record.NewRecordWithData(spaceRef, &result)); err != nil {
			return err
		}
		operationRecord := botSpaceOperation{CommandDigest: commandDigest, Result: result, CreatedAt: s.now().UTC()}
		return tx.Insert(ctx, record.NewRecordWithData(opRef, &operationRecord))
	})
	return result, err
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
	err = s.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		operation, found, readErr := readBotSettlementOperation(ctx, tx, opRef)
		if readErr != nil {
			return readErr
		}
		if found {
			if operation.CommandDigest != commandDigest || operation.Result.SettlementID != settlement.SettlementID {
				return ErrOperationConflict
			}
			result = operation.Result
			return nil
		}
		var existing models4splitus.BotSettlementReadModel
		if found, getErr := readRecord(ctx, tx, settlementRef, &existing); getErr != nil {
			return getErr
		} else if found {
			return ErrOperationConflict
		}
		result = cloneBotSettlement(settlement)
		if err := tx.Insert(ctx, record.NewRecordWithData(settlementRef, &result)); err != nil {
			return err
		}
		operationRecord := botSettlementOperation{CommandDigest: commandDigest, Result: result, CreatedAt: s.now().UTC()}
		return tx.Insert(ctx, record.NewRecordWithData(opRef, &operationRecord))
	})
	return result, err
}

func (s *DalgoBotBillStore) ListSettlements(ctx context.Context, spaceID, _ string) ([]models4splitus.BotSettlementReadModel, error) {
	if err := validateStorageID("spaceID", spaceID); err != nil {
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
	if err = validateStorageID("spaceID", binding.SpaceID); err != nil || binding.ChatID == 0 {
		return result, errors.New("chat binding requires Space and chat IDs")
	}
	digest, err := botCommandDigest("chat.bind", binding)
	if err != nil {
		return result, err
	}
	chatRef := s.chatRef(binding.SpaceID)
	opRef := record.NewKeyWithParentAndID(chatRef, botWorkflowOperations, operationID)
	err = s.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		operation, found, readErr := readBotChatOperation(ctx, tx, opRef)
		if readErr != nil {
			return readErr
		}
		if found {
			if operation.CommandDigest != digest || operation.Result.SpaceID != binding.SpaceID {
				return ErrOperationConflict
			}
			result = operation.Result
			return nil
		}
		result = binding
		if err := tx.Set(ctx, record.NewRecordWithData(chatRef, &result)); err != nil {
			return err
		}
		operationRecord := botChatOperation{CommandDigest: digest, Result: result, CreatedAt: s.now().UTC()}
		return tx.Insert(ctx, record.NewRecordWithData(opRef, &operationRecord))
	})
	return result, err
}

func (s *DalgoBotBillStore) readSpace(ctx context.Context, spaceID string) (models4splitus.BotSpaceSummary, error) {
	if err := validateStorageID("spaceID", spaceID); err != nil {
		return models4splitus.BotSpaceSummary{}, err
	}
	result := models4splitus.BotSpaceSummary{SpaceID: spaceID}
	found, err := readRecord(ctx, s.db, s.spaceRef(spaceID), &result)
	if !found && err == nil {
		return result, nil
	}
	if err != nil {
		return models4splitus.BotSpaceSummary{}, err
	}
	if result.SpaceID != spaceID {
		return models4splitus.BotSpaceSummary{}, ErrBotBillState
	}
	return cloneBotSpace(result), nil
}

func (s *DalgoBotBillStore) readSpaceBills(ctx context.Context, spaceID string) ([]models4splitus.BotBillReadModel, error) {
	if err := validateStorageID("spaceID", spaceID); err != nil {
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

func readBotBillOperation(ctx context.Context, tx dal.ReadSession, ref *record.Key) (botBillOperation, bool, error) {
	var operation botBillOperation
	found, err := readRecord(ctx, tx, ref, &operation)
	return operation, found, err
}

func readBotSpaceOperation(ctx context.Context, tx dal.ReadSession, ref *record.Key) (botSpaceOperation, bool, error) {
	var operation botSpaceOperation
	found, err := readRecord(ctx, tx, ref, &operation)
	return operation, found, err
}

func readBotSettlementOperation(ctx context.Context, tx dal.ReadSession, ref *record.Key) (botSettlementOperation, bool, error) {
	var operation botSettlementOperation
	found, err := readRecord(ctx, tx, ref, &operation)
	return operation, found, err
}

func readBotChatOperation(ctx context.Context, tx dal.ReadSession, ref *record.Key) (botChatOperation, bool, error) {
	var operation botChatOperation
	found, err := readRecord(ctx, tx, ref, &operation)
	return operation, found, err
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

func validateStoredBotBill(bill models4splitus.BotBillReadModel) error {
	if err := validateBillRef(bill.Ref); err != nil {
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
	if err := validateStorageID("spaceID", settlement.SpaceID); err != nil {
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
