package app4splitus

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"cloud.google.com/go/firestore"
	"github.com/sneat-co/splitus/backend/models4splitus"
	"google.golang.org/api/iterator"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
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

// FirestoreBotBillStore persists Telegram workflow state beside the canonical
// Splitus extension. The records in botBillWorkflows are command state and a
// read projection; finalized financial authority is written separately through
// FinalizedBillPoster into the canonical bills/allocationRevisions/postingIntents
// aggregate consumed by Splitus.app.
type FirestoreBotBillStore struct {
	client *firestore.Client
	now    func() time.Time
}

type firestoreBotBillOperation struct {
	CommandDigest string                          `firestore:"commandDigest"`
	Result        models4splitus.BotBillReadModel `firestore:"result"`
	CreatedAt     time.Time                       `firestore:"createdAt"`
}

type firestoreBotSpaceOperation struct {
	CommandDigest string                         `firestore:"commandDigest"`
	Result        models4splitus.BotSpaceSummary `firestore:"result"`
	CreatedAt     time.Time                      `firestore:"createdAt"`
}

type firestoreBotSettlementOperation struct {
	CommandDigest string                                `firestore:"commandDigest"`
	Result        models4splitus.BotSettlementReadModel `firestore:"result"`
	CreatedAt     time.Time                             `firestore:"createdAt"`
}

type firestoreBotChatOperation struct {
	CommandDigest string                        `firestore:"commandDigest"`
	Result        models4splitus.BotChatBinding `firestore:"result"`
	CreatedAt     time.Time                     `firestore:"createdAt"`
}

var _ BotBillStore = (*FirestoreBotBillStore)(nil)

func NewFirestoreBotBillStore(client *firestore.Client) (*FirestoreBotBillStore, error) {
	if client == nil {
		return nil, errors.New("firestore client is required")
	}
	return &FirestoreBotBillStore{client: client, now: time.Now}, nil
}

func (s *FirestoreBotBillStore) Create(ctx context.Context, operationID, commandDigest string, bill models4splitus.BotBillReadModel) (result models4splitus.BotBillReadModel, err error) {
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
	opRef := billRef.Collection(botWorkflowOperations).Doc(operationID)
	err = s.client.RunTransaction(ctx, func(ctx context.Context, tx *firestore.Transaction) error {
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
		if _, getErr := tx.Get(billRef); status.Code(getErr) != codes.NotFound {
			if getErr != nil {
				return getErr
			}
			return ErrOperationConflict
		}
		result = cloneBotBill(bill)
		if err := tx.Create(billRef, result); err != nil {
			return err
		}
		return tx.Create(opRef, firestoreBotBillOperation{CommandDigest: commandDigest, Result: result, CreatedAt: s.now().UTC()})
	})
	return result, err
}

func (s *FirestoreBotBillStore) Read(ctx context.Context, ref models4splitus.BillRef) (models4splitus.BotBillReadModel, error) {
	if err := validateBillRef(ref); err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	snapshot, err := s.billRef(ref).Get(ctx)
	if status.Code(err) == codes.NotFound {
		return models4splitus.BotBillReadModel{}, ErrBotBillNotFound
	}
	if err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	var bill models4splitus.BotBillReadModel
	if err = snapshot.DataTo(&bill); err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	if err = validateStoredBotBill(bill); err != nil || bill.Ref != ref {
		return models4splitus.BotBillReadModel{}, ErrBotBillState
	}
	return cloneBotBill(bill), nil
}

func (s *FirestoreBotBillStore) Update(ctx context.Context, operationID, commandDigest string, ref models4splitus.BillRef, update func(*models4splitus.BotBillReadModel) error) (result models4splitus.BotBillReadModel, err error) {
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
	opRef := billRef.Collection(botWorkflowOperations).Doc(operationID)
	err = s.client.RunTransaction(ctx, func(ctx context.Context, tx *firestore.Transaction) error {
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
		snapshot, getErr := tx.Get(billRef)
		if status.Code(getErr) == codes.NotFound {
			return ErrBotBillNotFound
		}
		if getErr != nil {
			return getErr
		}
		var current models4splitus.BotBillReadModel
		if getErr = snapshot.DataTo(&current); getErr != nil {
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
		if err := tx.Set(billRef, result); err != nil {
			return err
		}
		return tx.Create(opRef, firestoreBotBillOperation{CommandDigest: commandDigest, Result: result, CreatedAt: s.now().UTC()})
	})
	return result, err
}

func (s *FirestoreBotBillStore) ResolveLegacyBill(ctx context.Context, billID string) (models4splitus.BillRef, error) {
	if err := validateStorageID("billID", billID); err != nil {
		return models4splitus.BillRef{}, err
	}
	iter := s.client.CollectionGroup(botBillWorkflowsCollection).Where("ref.billID", "==", billID).Limit(2).Documents(ctx)
	defer iter.Stop()
	var found []models4splitus.BillRef
	for {
		snapshot, err := iter.Next()
		if err == iterator.Done {
			break
		}
		if err != nil {
			return models4splitus.BillRef{}, err
		}
		var bill models4splitus.BotBillReadModel
		if err = snapshot.DataTo(&bill); err != nil {
			return models4splitus.BillRef{}, err
		}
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

func (s *FirestoreBotBillStore) ListOutstandingForUser(ctx context.Context, spaceID, userID string) ([]models4splitus.BotBillSummary, error) {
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

func (s *FirestoreBotBillStore) ListBillsForSpace(ctx context.Context, spaceID string) ([]models4splitus.BotBillSummary, error) {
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

func (s *FirestoreBotBillStore) ReadGroup(ctx context.Context, spaceID string) (models4splitus.BotGroupReadModel, error) {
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
	snapshot, err := s.chatRef(spaceID).Get(ctx)
	if err == nil {
		err = snapshot.DataTo(&group.Chat)
	}
	if status.Code(err) == codes.NotFound {
		err = nil
	}
	return group, err
}

func (s *FirestoreBotBillStore) ReadUserSummary(ctx context.Context, spaceID, userID string) (models4splitus.BotUserSummary, error) {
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

func (s *FirestoreBotBillStore) UpdateSpace(ctx context.Context, operationID, commandDigest, spaceID string, update func(*models4splitus.BotSpaceSummary) error) (result models4splitus.BotSpaceSummary, err error) {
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
	opRef := spaceRef.Collection(botWorkflowOperations).Doc(operationID)
	err = s.client.RunTransaction(ctx, func(ctx context.Context, tx *firestore.Transaction) error {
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
		snapshot, getErr := tx.Get(spaceRef)
		if getErr == nil {
			if getErr = snapshot.DataTo(&space); getErr != nil {
				return getErr
			}
		} else if status.Code(getErr) != codes.NotFound {
			return getErr
		}
		if space.SpaceID != spaceID {
			return ErrBotBillState
		}
		if updateErr := update(&space); updateErr != nil {
			return updateErr
		}
		result = cloneBotSpace(space)
		if err := tx.Set(spaceRef, result); err != nil {
			return err
		}
		return tx.Create(opRef, firestoreBotSpaceOperation{CommandDigest: commandDigest, Result: result, CreatedAt: s.now().UTC()})
	})
	return result, err
}

func (s *FirestoreBotBillStore) SaveSettlement(ctx context.Context, operationID, commandDigest string, settlement models4splitus.BotSettlementReadModel) (result models4splitus.BotSettlementReadModel, err error) {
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
	opRef := s.extensionRef(settlement.SpaceID).Collection(botSettlementOpsCollection).Doc(operationID)
	err = s.client.RunTransaction(ctx, func(ctx context.Context, tx *firestore.Transaction) error {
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
		if _, getErr := tx.Get(settlementRef); status.Code(getErr) != codes.NotFound {
			if getErr != nil {
				return getErr
			}
			return ErrOperationConflict
		}
		result = cloneBotSettlement(settlement)
		if err := tx.Create(settlementRef, result); err != nil {
			return err
		}
		return tx.Create(opRef, firestoreBotSettlementOperation{CommandDigest: commandDigest, Result: result, CreatedAt: s.now().UTC()})
	})
	return result, err
}

func (s *FirestoreBotBillStore) ListSettlements(ctx context.Context, spaceID, _ string) ([]models4splitus.BotSettlementReadModel, error) {
	if err := validateStorageID("spaceID", spaceID); err != nil {
		return nil, err
	}
	iter := s.extensionRef(spaceID).Collection(botSettlementsCollection).Documents(ctx)
	defer iter.Stop()
	result := make([]models4splitus.BotSettlementReadModel, 0)
	for {
		snapshot, err := iter.Next()
		if err == iterator.Done {
			break
		}
		if err != nil {
			return nil, err
		}
		var settlement models4splitus.BotSettlementReadModel
		if err = snapshot.DataTo(&settlement); err != nil {
			return nil, err
		}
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

func (s *FirestoreBotBillStore) SearchInline(ctx context.Context, actorUserID, spaceID, query string, limit int) ([]models4splitus.BotBillSummary, error) {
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

func (s *FirestoreBotBillStore) BindChat(ctx context.Context, operationID string, binding models4splitus.BotChatBinding) (result models4splitus.BotChatBinding, err error) {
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
	opRef := chatRef.Collection(botWorkflowOperations).Doc(operationID)
	err = s.client.RunTransaction(ctx, func(ctx context.Context, tx *firestore.Transaction) error {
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
		if err := tx.Set(chatRef, result); err != nil {
			return err
		}
		return tx.Create(opRef, firestoreBotChatOperation{CommandDigest: digest, Result: result, CreatedAt: s.now().UTC()})
	})
	return result, err
}

func (s *FirestoreBotBillStore) readSpace(ctx context.Context, spaceID string) (models4splitus.BotSpaceSummary, error) {
	if err := validateStorageID("spaceID", spaceID); err != nil {
		return models4splitus.BotSpaceSummary{}, err
	}
	result := models4splitus.BotSpaceSummary{SpaceID: spaceID}
	snapshot, err := s.spaceRef(spaceID).Get(ctx)
	if status.Code(err) == codes.NotFound {
		return result, nil
	}
	if err != nil {
		return models4splitus.BotSpaceSummary{}, err
	}
	if err = snapshot.DataTo(&result); err != nil {
		return models4splitus.BotSpaceSummary{}, err
	}
	if result.SpaceID != spaceID {
		return models4splitus.BotSpaceSummary{}, ErrBotBillState
	}
	return cloneBotSpace(result), nil
}

func (s *FirestoreBotBillStore) readSpaceBills(ctx context.Context, spaceID string) ([]models4splitus.BotBillReadModel, error) {
	if err := validateStorageID("spaceID", spaceID); err != nil {
		return nil, err
	}
	iter := s.extensionRef(spaceID).Collection(botBillWorkflowsCollection).Documents(ctx)
	defer iter.Stop()
	result := make([]models4splitus.BotBillReadModel, 0)
	for {
		snapshot, err := iter.Next()
		if err == iterator.Done {
			break
		}
		if err != nil {
			return nil, err
		}
		var bill models4splitus.BotBillReadModel
		if err = snapshot.DataTo(&bill); err != nil {
			return nil, err
		}
		if err = validateStoredBotBill(bill); err != nil || bill.Ref.SpaceID != spaceID || bill.Ref.BillID != snapshot.Ref.ID {
			return nil, ErrBotBillState
		}
		result = append(result, cloneBotBill(bill))
	}
	return result, nil
}

func (s *FirestoreBotBillStore) extensionRef(spaceID string) *firestore.DocumentRef {
	return s.client.Doc("spaces/" + spaceID + "/ext/splitus")
}

func (s *FirestoreBotBillStore) billRef(ref models4splitus.BillRef) *firestore.DocumentRef {
	return s.extensionRef(ref.SpaceID).Collection(botBillWorkflowsCollection).Doc(ref.BillID)
}

func (s *FirestoreBotBillStore) spaceRef(spaceID string) *firestore.DocumentRef {
	return s.extensionRef(spaceID).Collection(botSpaceSummariesCollection).Doc(botSpaceSummaryDocument)
}

func (s *FirestoreBotBillStore) settlementRef(spaceID, settlementID string) *firestore.DocumentRef {
	return s.extensionRef(spaceID).Collection(botSettlementsCollection).Doc(settlementID)
}

func (s *FirestoreBotBillStore) chatRef(spaceID string) *firestore.DocumentRef {
	return s.extensionRef(spaceID).Collection(botChatBindingsCollection).Doc(botChatBindingDocument)
}

func readBotBillOperation(ctx context.Context, tx *firestore.Transaction, ref *firestore.DocumentRef) (firestoreBotBillOperation, bool, error) {
	var operation firestoreBotBillOperation
	snapshot, err := tx.Get(ref)
	if status.Code(err) == codes.NotFound {
		return operation, false, nil
	}
	if err != nil {
		return operation, false, err
	}
	if err = snapshot.DataTo(&operation); err != nil {
		return operation, false, err
	}
	return operation, true, nil
}

func readBotSpaceOperation(ctx context.Context, tx *firestore.Transaction, ref *firestore.DocumentRef) (firestoreBotSpaceOperation, bool, error) {
	var operation firestoreBotSpaceOperation
	snapshot, err := tx.Get(ref)
	if status.Code(err) == codes.NotFound {
		return operation, false, nil
	}
	if err != nil {
		return operation, false, err
	}
	if err = snapshot.DataTo(&operation); err != nil {
		return operation, false, err
	}
	return operation, true, nil
}

func readBotSettlementOperation(ctx context.Context, tx *firestore.Transaction, ref *firestore.DocumentRef) (firestoreBotSettlementOperation, bool, error) {
	var operation firestoreBotSettlementOperation
	snapshot, err := tx.Get(ref)
	if status.Code(err) == codes.NotFound {
		return operation, false, nil
	}
	if err != nil {
		return operation, false, err
	}
	if err = snapshot.DataTo(&operation); err != nil {
		return operation, false, err
	}
	return operation, true, nil
}

func readBotChatOperation(ctx context.Context, tx *firestore.Transaction, ref *firestore.DocumentRef) (firestoreBotChatOperation, bool, error) {
	var operation firestoreBotChatOperation
	snapshot, err := tx.Get(ref)
	if status.Code(err) == codes.NotFound {
		return operation, false, nil
	}
	if err != nil {
		return operation, false, err
	}
	if err = snapshot.DataTo(&operation); err != nil {
		return operation, false, err
	}
	return operation, true, nil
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
