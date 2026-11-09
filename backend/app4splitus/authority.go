package app4splitus

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/sneat-core-modules/spaceus/contract4spaceus"
	"github.com/sneat-co/sneat-core-modules/spaceus/dbo4spaceus"
	"github.com/sneat-co/sneat-ext-contracts/contactus/contactusmodels/const4contactus"
	"github.com/sneat-co/sneat-go-core/coretypes"
	"github.com/sneat-co/sneat-go-core/facade"
	"github.com/sneat-co/splitus/backend/dal4splitus"
	"github.com/sneat-co/splitus/backend/models4splitus"
)

const splitusCapability = "splitus"

func canonicalPersistenceTime(value time.Time) time.Time {
	return value.UTC().Truncate(time.Microsecond)
}

type CoreAuthorizer struct {
	authority coreAuthority
	now       func() time.Time
}

var _ BillAuthorizationV1 = (*CoreAuthorizer)(nil)

type coreAuthority interface {
	contract4spaceus.ExistingRoleCapabilityAuthority
	contract4spaceus.TransactionalReservationValidator
}

func NewCoreAuthorizer(authority coreAuthority) (*CoreAuthorizer, error) {
	if authority == nil {
		return nil, errors.New("core transaction reservation validator is required")
	}
	return &CoreAuthorizer{authority: authority, now: time.Now}, nil
}

var adminRoles = []string{const4contactus.SpaceMemberRoleAdmin, const4contactus.SpaceMemberRoleOwner}

func (a *CoreAuthorizer) PrepareAdmin(ctx facade.ContextWithUser, spaceID coretypes.SpaceID, actorID, action, payloadDigest string) (Authorization, error) {
	r, err := a.authority.ReserveExistingRoleCapability(ctx, contract4spaceus.ReserveRoleCapabilityRequest{ReserveCapabilityRequest: contract4spaceus.ReserveCapabilityRequest{SpaceID: spaceID, Capability: splitusCapability, Purpose: action, Stage: AuthorityModeAdmin, CommandID: AuthorityCommandID(string(spaceID), actorID, action, payloadDigest, 0), TTL: time.Minute}, RequiredRoles: adminRoles})
	return Authorization{reservation: r, mode: AuthorityModeAdmin}, err
}

// prepareAdminSave is the only Splitus command allowed to enable the Space
// capability. The role-aware reservation atomically verifies an owner/admin
// and records the module marker before the bill transaction revalidates both.
func (a *CoreAuthorizer) prepareAdminSave(ctx facade.ContextWithUser, spaceID coretypes.SpaceID, actorID, payloadDigest string) (Authorization, error) {
	r, err := a.authority.ReserveRoleCapability(ctx, contract4spaceus.ReserveRoleCapabilityRequest{ReserveCapabilityRequest: contract4spaceus.ReserveCapabilityRequest{SpaceID: spaceID, Capability: splitusCapability, Purpose: ActionSaveBill, Stage: AuthorityModeAdmin, CommandID: AuthorityCommandID(string(spaceID), actorID, ActionSaveBill, payloadDigest, 0), TTL: time.Minute}, RequiredRoles: adminRoles})
	return Authorization{reservation: r, mode: AuthorityModeAdmin}, err
}

func (a *CoreAuthorizer) PrepareMember(ctx facade.ContextWithUser, spaceID coretypes.SpaceID, actorID, action, payloadDigest string) (Authorization, error) {
	if action != ActionReadBill && action != ActionListBills {
		return Authorization{}, ErrUnauthorized
	}
	r, err := a.authority.ReserveExistingCapability(ctx, contract4spaceus.ReserveCapabilityRequest{SpaceID: spaceID, Capability: splitusCapability, Purpose: action, Stage: AuthorityModeMember, CommandID: AuthorityCommandID(string(spaceID), actorID, action, payloadDigest, 0), TTL: time.Minute})
	return Authorization{reservation: r, mode: AuthorityModeMember}, err
}

func (a *CoreAuthorizer) PrepareEditor(ctx facade.ContextWithUser, spaceID coretypes.SpaceID, actorID, action, payloadDigest string, grantRevision int64) (Authorization, error) {
	if action != ActionSaveBill && action != ActionPostBill {
		return Authorization{}, ErrUnauthorized
	}
	r, err := a.authority.ReserveExistingCapability(ctx, contract4spaceus.ReserveCapabilityRequest{SpaceID: spaceID, Capability: splitusCapability, Purpose: action, Stage: AuthorityModeEditor, CommandID: AuthorityCommandID(string(spaceID), actorID, action, payloadDigest, grantRevision), TTL: time.Minute})
	return Authorization{reservation: r, mode: AuthorityModeEditor, grantRevision: grantRevision}, err
}

// PreparePostBill obtains a fresh reservation for a durable worker attempt.
// It does not reuse the short-lived reservation that confirmed the browser
// command. The posting transaction still rechecks the current editor grant.
func (a *CoreAuthorizer) PreparePostBill(ctx context.Context, db dal.DB, spaceID, operationKey, actorID string) (Authorization, error) {
	if db == nil || coretypes.ValidateSpaceID(coretypes.SpaceID(spaceID)) != nil || validateStorageID("spaceID", spaceID) != nil || validateOpaqueID("operationKey", operationKey) != nil || validateStorageID("actorID", actorID) != nil {
		return Authorization{}, ErrUnauthorized
	}
	if authenticatedContextUserID(ctx) != actorID {
		return Authorization{}, ErrUnauthorized
	}
	userCtx := facade.NewContextWithUserID(facade.WithSneatDB(ctx, db), actorID)
	var intent models4splitus.PostingIntent
	if err := db.Get(ctx, record.NewRecordWithData(dal4splitus.PostingIntentKey(spaceID, operationKey), &intent)); err != nil {
		return Authorization{}, err
	}
	if intent.SpaceID != spaceID || intent.OperationKey != operationKey || intent.RecorderUserID != actorID {
		return Authorization{}, ErrUnauthorized
	}
	switch intent.AuthorityMode {
	case AuthorityModeAdmin:
		return a.PrepareAdmin(userCtx, coretypes.SpaceID(spaceID), actorID, ActionPostBill, intent.InputDigest)
	case AuthorityModeEditor:
		return a.PrepareEditor(userCtx, coretypes.SpaceID(spaceID), actorID, ActionPostBill, intent.InputDigest, intent.EditorGrantRevision)
	default:
		return Authorization{}, ErrUnauthorized
	}
}

func (a *CoreAuthorizer) PrepareSaveBill(ctx context.Context, db dal.DB, spaceID, actorID, payloadDigest string) (Authorization, error) {
	if db == nil || coretypes.ValidateSpaceID(coretypes.SpaceID(spaceID)) != nil || validateStorageID("spaceID", spaceID) != nil || validateStorageID("actorID", actorID) != nil || authenticatedContextUserID(ctx) != actorID {
		return Authorization{}, ErrUnauthorized
	}
	userCtx := facade.NewContextWithUserID(facade.WithSneatDB(ctx, db), actorID)
	var grant models4splitus.BillEditorGrant
	err := db.Get(ctx, record.NewRecordWithData(dal4splitus.BillEditorGrantKey(spaceID, actorID), &grant))
	if err != nil && !record.IsNotFound(err) {
		return Authorization{}, err
	}
	if err == nil && grant.SpaceID == spaceID && grant.UserID == actorID && grant.Revision > 0 && grant.RevokedAt == nil && !grant.ExpiresAt.IsZero() && a.now().UTC().Before(grant.ExpiresAt) {
		return a.PrepareEditor(userCtx, coretypes.SpaceID(spaceID), actorID, ActionSaveBill, payloadDigest, grant.Revision)
	}
	return a.prepareAdminSave(userCtx, coretypes.SpaceID(spaceID), actorID, payloadDigest)
}

func (a *CoreAuthorizer) PrepareReadBills(ctx context.Context, db dal.DB, spaceID, actorID, action, payloadDigest string) (Authorization, error) {
	if db == nil || coretypes.ValidateSpaceID(coretypes.SpaceID(spaceID)) != nil || validateStorageID("spaceID", spaceID) != nil || validateStorageID("actorID", actorID) != nil || authenticatedContextUserID(ctx) != actorID || (action != ActionReadBill && action != ActionListBills) {
		return Authorization{}, ErrUnauthorized
	}
	userCtx := facade.NewContextWithUserID(facade.WithSneatDB(ctx, db), actorID)
	return a.PrepareMember(userCtx, coretypes.SpaceID(spaceID), actorID, action, payloadDigest)
}

func (a *CoreAuthorizer) AuthorizeBillMutation(ctx context.Context, tx dal.ReadwriteTransaction, request AuthorizationRequest) error {
	if a == nil || a.authority == nil || a.now == nil || tx == nil {
		return ErrUnauthorized
	}
	proof := request.Authorization
	r := proof.reservation
	if authenticatedContextUserID(ctx) != request.ActorID || request.ActorID == "" {
		return ErrUnauthorized
	}
	if string(r.SpaceID) != request.SpaceID || r.ActorID != request.ActorID || r.Capability != splitusCapability || r.Purpose != request.Action || r.Stage != proof.mode {
		return ErrUnauthorized
	}
	commandID := AuthorityCommandID(request.SpaceID, request.ActorID, request.Action, request.PayloadDigest, proof.grantRevision)
	if r.CommandDigest != commandDigest(commandID) {
		return ErrUnauthorized
	}
	observedAt := a.now().UTC()
	if err := a.authority.ValidateReservationInTransaction(ctx, tx, r, observedAt); err != nil {
		return fmt.Errorf("%w: %v", ErrUnauthorized, err)
	}
	if request.Action == ActionGrantEditor {
		space := dbo4spaceus.NewSpaceEntry(r.SpaceID)
		if err := tx.Get(ctx, space.Record); err != nil || !space.Data.HasUser(request.SubjectUserID) {
			return ErrUnauthorized
		}
	}
	evidence := dbo4spaceus.NewCapabilityReservationEntry(r.SpaceID, r.CommandDigest)
	if err := tx.Get(ctx, evidence.Record); err != nil {
		return ErrUnauthorized
	}
	bootstrapSave := proof.mode == AuthorityModeAdmin && request.Action == ActionSaveBill
	if !evidence.Data.RequiresExistingCapability && !bootstrapSave {
		return ErrUnauthorized
	}
	switch proof.mode {
	case AuthorityModeAdmin:
		if proof.grantRevision != 0 || !adminAction(request.Action) || !slices.Equal(evidence.Data.RequiredRoles, adminRoles) {
			return ErrUnauthorized
		}
		return nil
	case AuthorityModeEditor:
		if request.Action != ActionSaveBill && request.Action != ActionPostBill {
			return ErrUnauthorized
		}
		grant := models4splitus.BillEditorGrant{}
		rec := record.NewRecordWithData(dal4splitus.BillEditorGrantKey(request.SpaceID, request.ActorID), &grant)
		if err := tx.Get(ctx, rec); err != nil {
			return fmt.Errorf("%w: editor grant unavailable", ErrUnauthorized)
		}
		if len(evidence.Data.RequiredRoles) != 0 || grant.SpaceID != request.SpaceID || grant.UserID != request.ActorID || grant.Revision != proof.grantRevision || grant.RevokedAt != nil || grant.ExpiresAt.IsZero() || !observedAt.Before(grant.ExpiresAt) {
			return ErrUnauthorized
		}
		return nil
	case AuthorityModeMember:
		if (request.Action != ActionReadBill && request.Action != ActionListBills) || proof.grantRevision != 0 || len(evidence.Data.RequiredRoles) != 0 {
			return ErrUnauthorized
		}
		return nil
	default:
		return ErrUnauthorized
	}
}

func adminAction(action string) bool {
	return action == ActionSaveBill || action == ActionPostBill || action == ActionGrantEditor || action == ActionRevokeEditor || action == ActionReadBill || action == ActionListBills
}

func authenticatedContextUserID(ctx context.Context) (userID string) {
	defer func() {
		if recover() != nil {
			userID = ""
		}
	}()
	return facade.GetUserContext(ctx).GetUserID()
}

type GrantEditorCommand struct {
	SpaceID, AdminUserID, EditorUserID string
	Revision                           int64
	ExpiresAt                          time.Time
	Authorization                      Authorization
}

func EditorGrantPayloadDigest(spaceID, editorID string, revision int64, expiresAt time.Time) string {
	return opaqueDigest("editor-grant", spaceID, editorID, fmt.Sprint(revision), expiresAt.UTC().Format(time.RFC3339Nano))
}

func (s *Service) GrantBillEditor(ctx context.Context, cmd GrantEditorCommand) (models4splitus.BillEditorGrant, error) {
	return s.changeBillEditor(ctx, cmd, false)
}

func (s *Service) RevokeBillEditor(ctx context.Context, cmd GrantEditorCommand) (models4splitus.BillEditorGrant, error) {
	return s.changeBillEditor(ctx, cmd, true)
}

func (s *Service) changeBillEditor(ctx context.Context, cmd GrantEditorCommand, revoke bool) (grant models4splitus.BillEditorGrant, err error) {
	operationTime := s.now().UTC()
	if err = coretypes.ValidateSpaceID(coretypes.SpaceID(cmd.SpaceID)); err != nil {
		return
	}
	if err = validateStorageID("spaceID", cmd.SpaceID); err != nil {
		return
	}
	if err = validateStorageID("adminUserID", cmd.AdminUserID); err != nil {
		return
	}
	if err = validateStorageID("editorUserID", cmd.EditorUserID); err != nil {
		return
	}
	if cmd.Revision <= 0 {
		return grant, errors.New("positive grant revision is required")
	}
	expiresAt := canonicalPersistenceTime(cmd.ExpiresAt)
	if !revoke && !operationTime.Before(expiresAt) {
		return grant, errors.New("editor grant expiry must be in the future")
	}
	action := ActionGrantEditor
	if revoke {
		action = ActionRevokeEditor
	}
	payload := EditorGrantPayloadDigest(cmd.SpaceID, cmd.EditorUserID, cmd.Revision, cmd.ExpiresAt)
	err = s.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		if err := s.authorizer.AuthorizeBillMutation(ctx, tx, AuthorizationRequest{SpaceID: cmd.SpaceID, ActorID: cmd.AdminUserID, SubjectUserID: cmd.EditorUserID, Action: action, PayloadDigest: payload, Authorization: cmd.Authorization}); err != nil {
			return err
		}
		r := record.NewRecordWithData(dal4splitus.BillEditorGrantKey(cmd.SpaceID, cmd.EditorUserID), &models4splitus.BillEditorGrant{})
		getErr := tx.Get(ctx, r)
		if getErr != nil && !record.IsNotFound(getErr) {
			return getErr
		}
		if record.IsNotFound(getErr) {
			if revoke || cmd.Revision != 1 {
				return ErrConflict
			}
			grant = models4splitus.BillEditorGrant{SpaceID: cmd.SpaceID, UserID: cmd.EditorUserID, Revision: 1, GrantedByUserID: cmd.AdminUserID, IssuedAt: operationTime, ExpiresAt: expiresAt}
			return tx.Insert(ctx, record.NewRecordWithData(r.Key(), &grant))
		}
		current := *r.Data().(*models4splitus.BillEditorGrant)
		if current.SpaceID != cmd.SpaceID || current.UserID != cmd.EditorUserID {
			return ErrConflict
		}
		if cmd.Revision == current.Revision {
			if !revoke && current.GrantedByUserID == cmd.AdminUserID && current.RevokedAt == nil && current.ExpiresAt.Equal(expiresAt) {
				grant = current
				return nil
			}
			if revoke && current.GrantedByUserID == cmd.AdminUserID && current.RevokedAt != nil {
				grant = current
				return nil
			}
			return ErrConflict
		}
		if cmd.Revision != current.Revision+1 {
			return ErrConflict
		}
		grant = current
		grant.Revision = cmd.Revision
		grant.GrantedByUserID = cmd.AdminUserID
		if revoke {
			grant.RevokedAt = &operationTime
		} else {
			grant.RevokedAt = nil
			grant.ExpiresAt = expiresAt
			grant.IssuedAt = operationTime
		}
		return tx.Set(ctx, record.NewRecordWithData(r.Key(), &grant))
	})
	return
}

type ReadBillCommand struct {
	SpaceID, BillID, ReaderUserID string
	Authorization                 Authorization
}

func BillReadPayloadDigest(spaceID, billID string) string {
	return opaqueDigest("bill-read", spaceID, billID)
}

func (s *Service) ReadBill(ctx context.Context, cmd ReadBillCommand) (bill models4splitus.Bill, err error) {
	if err = coretypes.ValidateSpaceID(coretypes.SpaceID(cmd.SpaceID)); err != nil {
		return
	}
	if err = validateStorageID("spaceID", cmd.SpaceID); err != nil {
		return
	}
	if err = validateStorageID("billID", cmd.BillID); err != nil {
		return
	}
	if err = validateStorageID("readerUserID", cmd.ReaderUserID); err != nil {
		return
	}
	err = s.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		if err := s.authorizer.AuthorizeBillMutation(ctx, tx, AuthorizationRequest{SpaceID: cmd.SpaceID, ActorID: cmd.ReaderUserID, Action: ActionReadBill, PayloadDigest: BillReadPayloadDigest(cmd.SpaceID, cmd.BillID), Authorization: cmd.Authorization}); err != nil {
			return err
		}
		return tx.Get(ctx, record.NewRecordWithData(dal4splitus.BillKey(cmd.SpaceID, cmd.BillID), &bill))
	})
	return
}
