package app4splitus

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/sneat-core-modules/spaceus/dbo4spaceus"
	"github.com/sneat-co/sneat-ext-contracts/debtus/contract4debtus"
	"github.com/sneat-co/sneat-ext-contracts/splitus/contract4splitus"
	"github.com/sneat-co/sneat-go-core/coretypes"
	"github.com/sneat-co/splitus/backend/dal4splitus"
	"github.com/sneat-co/splitus/backend/models4splitus"
)

var (
	ErrNotFound              = errors.New("bill not found")
	ErrProjectionUnavailable = errors.New("projection provider is temporarily unavailable")
)

// BillAuthorizationV1 prepares short-lived authority evidence. CoreAuthorizer
// implements this with current Space membership, enabled-module capability,
// admin roles, and durable editor grants.
type BillAuthorizationV1 interface {
	PrepareSaveBill(context.Context, dal.DB, string, string, string) (Authorization, error)
	PrepareReadBills(context.Context, dal.DB, string, string, string, string) (Authorization, error)
	PreparePostBill(context.Context, dal.DB, string, string, string) (Authorization, error)
}

// ActorContactResolver keeps Contactus identity resolution outside Splitus.
// Contact IDs remain opaque here; the resolver only identifies which opaque
// contact belongs to the authenticated actor for list-item own totals.
type ActorContactResolver interface {
	ResolveActorContactID(context.Context, string, string) (string, error)
}

type BillProviderV1 struct {
	service   *Service
	authority BillAuthorizationV1
	contacts  ActorContactResolver
}

var _ contract4splitus.BillServiceV1 = (*BillProviderV1)(nil)

func NewBillProviderV1(service *Service, authority BillAuthorizationV1, contacts ActorContactResolver) (*BillProviderV1, error) {
	if service == nil || service.db == nil || service.obligations == nil {
		return nil, errors.New("complete Splitus service is required")
	}
	if authority == nil {
		return nil, errors.New("bill authority is required")
	}
	if contacts == nil {
		return nil, errors.New("actor-contact resolver is required")
	}
	return &BillProviderV1{service: service, authority: authority, contacts: contacts}, nil
}

func (p *BillProviderV1) CreateBill(ctx context.Context, authenticatedUserID string, request contract4splitus.CreateBillV1Request) (contract4splitus.CreateBillV1Response, error) {
	if err := request.Validate(); err != nil {
		return contract4splitus.CreateBillV1Response{}, err
	}
	if err := request.ValidateAuthenticatedRecorder(authenticatedUserID); err != nil {
		return contract4splitus.CreateBillV1Response{}, fmt.Errorf("%w: %v", ErrUnauthorized, err)
	}
	normalizeExpectedComparison(&request)
	command, err := createCommand(request)
	if err != nil {
		return contract4splitus.CreateBillV1Response{}, err
	}
	revision, _, err := buildRevision(command)
	if err != nil {
		return contract4splitus.CreateBillV1Response{}, err
	}
	command.Authorization, err = p.authority.PrepareSaveBill(ctx, p.service.db, request.SpaceID, authenticatedUserID, revision.AllocationDigest)
	if err != nil {
		return contract4splitus.CreateBillV1Response{}, fmt.Errorf("%w: %v", ErrUnauthorized, err)
	}
	intent, err := p.service.SaveBill(ctx, command)
	if err != nil {
		return contract4splitus.CreateBillV1Response{}, err
	}
	if intent.Status != contract4debtus.PostingStatusApplied && intent.Status != contract4debtus.PostingStatusAttention {
		postAuthorization, authErr := p.authority.PreparePostBill(ctx, p.service.db, request.SpaceID, intent.OperationKey, authenticatedUserID)
		if authErr != nil {
			return contract4splitus.CreateBillV1Response{}, fmt.Errorf("%w: posting authorization changed: %v", ErrProjectionUnavailable, authErr)
		}
		intent, err = p.service.PostBill(ctx, request.SpaceID, intent.OperationKey, authenticatedUserID, postAuthorization)
		if err != nil {
			return contract4splitus.CreateBillV1Response{}, fmt.Errorf("%w: %v", ErrProjectionUnavailable, err)
		}
	}
	bill, revisionStored, persistedIntent, err := p.loadAggregateAndIntent(ctx, request.SpaceID, request.BillID, authenticatedUserID)
	if err != nil {
		return contract4splitus.CreateBillV1Response{}, err
	}
	output, err := p.toBillV1(ctx, authenticatedUserID, bill, revisionStored, persistedIntent)
	if err != nil {
		return contract4splitus.CreateBillV1Response{}, err
	}
	response := contract4splitus.CreateBillV1Response{ContractVersion: contract4splitus.BillContractVersion, Bill: output}
	if err := response.Validate(); err != nil {
		return contract4splitus.CreateBillV1Response{}, fmt.Errorf("invalid persisted Splitus bill: %w", err)
	}
	return response, nil
}

func normalizeExpectedComparison(request *contract4splitus.CreateBillV1Request) {
	occurrence := request.RecurringOccurrence
	if occurrence == nil {
		return
	}
	if occurrence.ExpectedAmount == nil {
		occurrence.ExpectedComparison = contract4splitus.ExpectedActualNotAvailable
		return
	}
	actual, actualErr := request.ActualAmount.MinorUnits()
	expected, expectedErr := occurrence.ExpectedAmount.MinorUnits()
	if actualErr != nil || expectedErr != nil {
		return // Validate reported malformed amounts before this normalization.
	}
	occurrence.ExpectedComparison = contract4splitus.ExpectedActualMatches
	if actual > expected {
		occurrence.ExpectedComparison = contract4splitus.ExpectedActualIncreased
	} else if actual < expected {
		occurrence.ExpectedComparison = contract4splitus.ExpectedActualDecreased
	}
}

func (p *BillProviderV1) GetBill(ctx context.Context, authenticatedUserID string, request contract4splitus.GetBillV1Request) (contract4splitus.GetBillV1Response, error) {
	if err := request.Validate(); err != nil {
		return contract4splitus.GetBillV1Response{}, err
	}
	if err := coretypes.ValidateSpaceID(coretypes.SpaceID(request.SpaceID)); err != nil {
		return contract4splitus.GetBillV1Response{}, fmt.Errorf("%w: %v", contract4splitus.ErrInvalidRequest, err)
	}
	if err := validateStorageID("authenticatedUserID", authenticatedUserID); err != nil || authenticatedContextUserID(ctx) != authenticatedUserID {
		return contract4splitus.GetBillV1Response{}, ErrUnauthorized
	}
	bill, revision, intent, err := p.loadAggregateAndIntent(ctx, request.SpaceID, request.BillID, authenticatedUserID)
	if err != nil {
		return contract4splitus.GetBillV1Response{}, err
	}
	output, err := p.toBillV1(ctx, authenticatedUserID, bill, revision, intent)
	if err != nil {
		return contract4splitus.GetBillV1Response{}, err
	}
	response := contract4splitus.GetBillV1Response{ContractVersion: contract4splitus.BillContractVersion, Bill: output}
	if err := response.Validate(); err != nil {
		return contract4splitus.GetBillV1Response{}, fmt.Errorf("invalid persisted Splitus bill: %w", err)
	}
	return response, nil
}

func (p *BillProviderV1) ListBills(ctx context.Context, authenticatedUserID string, request contract4splitus.ListBillsV1Request) (contract4splitus.ListBillsV1Response, error) {
	records, actorContactID, nextCursor, err := p.listStoredBills(ctx, authenticatedUserID, request)
	if err != nil {
		return contract4splitus.ListBillsV1Response{}, err
	}
	items := make([]contract4splitus.BillListItemV1, 0, len(records))
	for _, rec := range records {
		stored := *rec.Data().(*models4splitus.Bill)
		revision, intent, projectionErr := p.loadStoredProjection(ctx, stored)
		if projectionErr != nil {
			return contract4splitus.ListBillsV1Response{}, projectionErr
		}
		item, itemErr := p.toListItem(ctx, authenticatedUserID, actorContactID, stored, revision, intent)
		if itemErr != nil {
			return contract4splitus.ListBillsV1Response{}, itemErr
		}
		items = append(items, item)
	}
	response := contract4splitus.ListBillsV1Response{ContractVersion: contract4splitus.BillContractVersion, PageSize: request.PageSize, Items: items, NextCursor: nextCursor}
	if err := response.Validate(request.PageSize); err != nil {
		return contract4splitus.ListBillsV1Response{}, fmt.Errorf("invalid Splitus bill page: %w", err)
	}
	return response, nil
}

// ListBillDetails returns the accepted full bill revisions for a bounded page.
// Cross-extension consumers use this owner facade when allocation, source and
// current Debtus state must remain intact; no Splitus documents are copied.
func (p *BillProviderV1) ListBillDetails(ctx context.Context, authenticatedUserID string, request contract4splitus.ListBillsV1Request) (items []contract4splitus.BillV1, nextCursor *string, err error) {
	records, _, nextCursor, err := p.listStoredBills(ctx, authenticatedUserID, request)
	if err != nil {
		return nil, nil, err
	}
	items = make([]contract4splitus.BillV1, 0, len(records))
	for _, rec := range records {
		stored := *rec.Data().(*models4splitus.Bill)
		revision, intent, projectionErr := p.loadStoredProjection(ctx, stored)
		if projectionErr != nil {
			return nil, nil, projectionErr
		}
		bill, itemErr := p.toBillV1(ctx, authenticatedUserID, stored, revision, intent)
		if itemErr != nil {
			return nil, nil, itemErr
		}
		items = append(items, bill)
	}
	return items, nextCursor, nil
}

func (p *BillProviderV1) listStoredBills(ctx context.Context, authenticatedUserID string, request contract4splitus.ListBillsV1Request) (records []record.Record, actorContactID string, nextCursor *string, err error) {
	if err := request.Validate(); err != nil {
		return nil, "", nil, err
	}
	if err := coretypes.ValidateSpaceID(coretypes.SpaceID(request.SpaceID)); err != nil {
		return nil, "", nil, fmt.Errorf("%w: %v", contract4splitus.ErrInvalidRequest, err)
	}
	if err := validateStorageID("authenticatedUserID", authenticatedUserID); err != nil || authenticatedContextUserID(ctx) != authenticatedUserID {
		return nil, "", nil, ErrUnauthorized
	}
	space := dbo4spaceus.NewSpaceEntry(coretypes.SpaceID(request.SpaceID))
	if err := p.service.db.Get(ctx, space.Record); err != nil {
		if record.IsNotFound(err) {
			return nil, "", nil, ErrUnauthorized
		}
		return nil, "", nil, fmt.Errorf("read Space membership: %w", err)
	}
	if !space.Data.HasUser(authenticatedUserID) {
		return nil, "", nil, ErrUnauthorized
	}
	// A newly created Space legitimately has no Splitus module marker or
	// documents yet. Membership was checked above; return the empty collection
	// without creating module state as a side effect of a read.
	if !slices.Contains(space.Data.Modules, splitusCapability) {
		return []record.Record{}, "", nil, nil
	}
	filterDigest := billListFilterDigest(request)
	auth, err := p.authority.PrepareReadBills(ctx, p.service.db, request.SpaceID, authenticatedUserID, ActionListBills, filterDigest)
	if err != nil {
		return nil, "", nil, fmt.Errorf("%w: %v", ErrUnauthorized, err)
	}
	after, err := decodeBillCursor(request)
	if err != nil {
		return nil, "", nil, err
	}
	parent := dal4splitus.BillKey(request.SpaceID, "cursor-parent").Parent()
	collection := dal.NewCollectionRef(models4splitus.BillsCollection, "", parent)
	query := dal.From(collection).NewQuery().OrderBy(dal.AscendingField("billID")).Limit(request.PageSize + 1)
	if after != "" {
		query.StartAfter(dal.Cursor(after))
	}
	structured := query.SelectIntoRecord(func() record.Record {
		return record.NewRecordWithData(record.NewIncompleteKey(models4splitus.BillsCollection, reflect.String, parent), &models4splitus.Bill{})
	})
	records = nil
	err = p.service.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		if err := p.service.authorizer.AuthorizeBillMutation(ctx, tx, AuthorizationRequest{SpaceID: request.SpaceID, ActorID: authenticatedUserID, Action: ActionListBills, PayloadDigest: filterDigest, Authorization: auth}); err != nil {
			return fmt.Errorf("%w: %v", ErrUnauthorized, err)
		}
		var queryErr error
		records, queryErr = dal.ExecuteQueryAndReadAllToRecords(ctx, structured, tx, dal.WithLimit(request.PageSize+1))
		if errors.Is(queryErr, dal.ErrLimitReached) {
			return nil
		}
		return queryErr
	})
	if err != nil && !errors.Is(err, dal.ErrLimitReached) {
		return nil, "", nil, err
	}
	more := len(records) > request.PageSize
	if more {
		records = records[:request.PageSize]
	}
	actorContactID, err = p.contacts.ResolveActorContactID(ctx, request.SpaceID, authenticatedUserID)
	if err != nil {
		return nil, "", nil, fmt.Errorf("resolve actor contact: %w", err)
	}
	if err := validateStorageID("resolved actor contactID", actorContactID); err != nil {
		return nil, "", nil, fmt.Errorf("resolve actor contact: %w", err)
	}
	filtered := make([]record.Record, 0, len(records))
	for _, rec := range records {
		stored := *rec.Data().(*models4splitus.Bill)
		if stored.SpaceID != request.SpaceID || stored.BillID != rec.Key().ID {
			return nil, "", nil, ErrConflict
		}
		if !matchesBillListFilter(stored, request) {
			continue
		}
		filtered = append(filtered, rec)
	}
	if more && len(records) > 0 {
		cursor := encodeBillCursor(request, records[len(records)-1].Data().(*models4splitus.Bill).BillID)
		nextCursor = &cursor
	}
	return filtered, actorContactID, nextCursor, nil
}

// matchesBillListFilter deliberately runs after the single-field billID page
// query. That keeps every page bounded and deployable without a growing matrix
// of Firestore composite indexes. A filtered page may be short or empty while
// NextCursor remains present; callers continue until it is absent.
func matchesBillListFilter(bill models4splitus.Bill, request contract4splitus.ListBillsV1Request) bool {
	if request.UtilityKind == nil && request.Period == nil {
		return true
	}
	if bill.Utility == nil || bill.BillKind != string(contract4splitus.BillKindUtility) {
		return false
	}
	if request.UtilityKind != nil && bill.Utility.UtilityKind != string(*request.UtilityKind) {
		return false
	}
	return request.Period == nil || bill.Utility.Period.StartDate == request.Period.StartDate && bill.Utility.Period.EndDate == request.Period.EndDate
}

func (p *BillProviderV1) loadStoredProjection(ctx context.Context, bill models4splitus.Bill) (revision models4splitus.AllocationRevision, intent models4splitus.PostingIntent, err error) {
	if bill.LatestRevision <= 0 {
		return revision, intent, ErrConflict
	}
	operationKey := bill.OperationKey
	if operationKey == "" {
		operationKey = "splitus-bill-" + opaqueDigest(bill.SpaceID, bill.BillID, fmt.Sprint(bill.LatestRevision))
	}
	revisionRecord := record.NewRecordWithData(dal4splitus.AllocationRevisionKey(bill.SpaceID, bill.BillID, uint64(bill.LatestRevision)), &revision)
	intentRecord := record.NewRecordWithData(dal4splitus.PostingIntentKey(bill.SpaceID, operationKey), &intent)
	if err = p.service.db.GetMulti(ctx, []record.Record{revisionRecord, intentRecord}); err != nil {
		return revision, intent, err
	}
	if revision.SpaceID != bill.SpaceID || revision.BillID != bill.BillID || revision.Revision != bill.LatestRevision || revision.AllocationDigest != bill.LatestDigest || intent.SpaceID != bill.SpaceID || intent.BillID != bill.BillID || intent.Revision != bill.LatestRevision || intent.AllocationDigest != bill.LatestDigest || intent.OperationKey != operationKey {
		return revision, intent, ErrConflict
	}
	return revision, intent, nil
}
