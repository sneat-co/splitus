package app4splitus

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/sneat-core-modules/spaceus/contract4spaceus"
	"github.com/sneat-co/sneat-core-modules/spaceus/facade4spaceus"
	"github.com/sneat-co/sneat-go-core/facade"
	"github.com/sneat-co/splitus/backend/dal4splitus"
	"github.com/sneat-co/splitus/backend/models4splitus"
)

func TestNewCoreAuthorizerRequiresAuthority(t *testing.T) {
	t.Parallel()
	if authorizer, err := NewCoreAuthorizer(nil); err == nil || authorizer != nil {
		t.Fatalf("authorizer = %v, err = %v", authorizer, err)
	}
}

// household is a Space with the services that change its bills and editors.
type household struct {
	db         dal.DB
	authorizer *CoreAuthorizer
	service    *Service
	expires    time.Time
}

func newHousehold(t *testing.T, db dal.DB) household {
	t.Helper()
	authorizer := newCoreAuthorizer(t)
	service, err := NewService(db, authorizer, &scriptedDebtus{})
	if err != nil {
		t.Fatal(err)
	}
	return household{db: db, authorizer: authorizer, service: service, expires: storageNow().Add(time.Hour)}
}

func (h household) changeEditor(revoke bool, revision int64, expires time.Time) (grant models4splitus.BillEditorGrant, err error) {
	action, change := ActionGrantEditor, h.service.GrantBillEditor
	if revoke {
		action, change = ActionRevokeEditor, h.service.RevokeBillEditor
	}
	ctx := facade.NewContextWithUserID(facade.WithSneatDB(context.Background(), h.db), ownerID)
	auth, err := h.authorizer.PrepareAdmin(ctx, billSpaceID, ownerID, action, EditorGrantPayloadDigest(billSpaceID, flatmateID, revision, expires))
	if err != nil {
		return grant, err
	}
	return change(asUser(ownerID), GrantEditorCommand{SpaceID: billSpaceID, AdminUserID: ownerID, EditorUserID: flatmateID, Revision: revision, ExpiresAt: expires, Authorization: auth})
}

// saveAsEditor saves a bill the way the public provider does for the flatmate.
func (h household) saveAsEditor() error {
	cmd := validSaveCommand()
	cmd.SpaceID, cmd.BillID, cmd.RecorderUserID = billSpaceID, billID1, flatmateID
	revision, _, err := buildRevision(cmd)
	if err != nil {
		return err
	}
	if cmd.Authorization, err = h.authorizer.PrepareSaveBill(asUser(flatmateID), h.db, billSpaceID, flatmateID, revision.AllocationDigest); err != nil {
		return err
	}
	_, err = h.service.SaveBill(asUser(flatmateID), cmd)
	return err
}

func TestEditorGrantLifecycle(t *testing.T) {
	t.Parallel()
	h := newHousehold(t, householdDB(t))
	if err := h.saveAsEditor(); err == nil {
		t.Fatal("a member without a grant saved a bill")
	}
	for _, step := range []struct {
		name     string
		revoke   bool
		revision int64
		expires  time.Time
		want     error
	}{
		{name: "revoke before any grant", revoke: true, revision: 1, expires: h.expires, want: ErrConflict},
		{name: "first grant out of order", revision: 2, expires: h.expires, want: ErrConflict},
		{name: "grant", revision: 1, expires: h.expires},
		{name: "same revision, another expiry", revision: 1, expires: h.expires.Add(time.Hour), want: ErrConflict},
		{name: "skipped revision", revision: 3, expires: h.expires, want: ErrConflict},
		{name: "revoke", revoke: true, revision: 2, expires: h.expires},
		{name: "grant again", revision: 3, expires: h.expires.Add(time.Minute)},
	} {
		grant, err := h.changeEditor(step.revoke, step.revision, step.expires)
		if !errors.Is(err, step.want) {
			t.Fatalf("%s: error = %v, want %v", step.name, err, step.want)
		}
		if step.want == nil && (grant.Revision != step.revision || (grant.RevokedAt != nil) != step.revoke || !grant.ExpiresAt.Equal(h.expires) && !grant.ExpiresAt.Equal(step.expires)) {
			t.Fatalf("%s: grant = %+v", step.name, grant)
		}
		if saveErr := h.saveAsEditor(); step.want == nil && (saveErr != nil) != step.revoke {
			t.Fatalf("%s: editor save error = %v", step.name, saveErr)
		}
	}
	var stored models4splitus.BillEditorGrant
	if err := h.db.Get(context.Background(), record.NewRecordWithData(dal4splitus.BillEditorGrantKey(billSpaceID, flatmateID), &stored)); err != nil || stored.RevokedAt != nil || !stored.ExpiresAt.Equal(h.expires.Add(time.Minute)) || stored.Revision != 3 {
		t.Fatalf("stored grant = %+v, err = %v", stored, err)
	}
}

func TestEditorCommandsReportEveryStorageFailure(t *testing.T) {
	t.Parallel()
	expires := storageNow().Add(time.Hour)
	granted := func(t *testing.T) dal.DB {
		h := newHousehold(t, householdDB(t))
		if _, err := h.changeEditor(false, 1, expires); err != nil {
			t.Fatal(err)
		}
		return h.db
	}
	for name, tc := range map[string]struct {
		seed func(*testing.T) dal.DB
		call func(household) error
	}{
		"grant":          {householdDB, func(h household) error { _, err := h.changeEditor(false, 1, expires); return err }},
		"revoke":         {granted, func(h household) error { _, err := h.changeEditor(true, 2, expires); return err }},
		"save as editor": {granted, household.saveAsEditor},
	} {
		t.Run(name, func(t *testing.T) {
			requireStorageFailuresReported(t, tc.seed, func(db dal.DB) error { return tc.call(newHousehold(t, db)) }, ErrUnauthorized)
		})
	}
}

func TestEditorAndReadCommandsRejectInvalidArguments(t *testing.T) {
	t.Parallel()
	db := &faultDB{}
	service := &Service{db: db, now: storageNow}
	valid := GrantEditorCommand{SpaceID: billSpaceID, AdminUserID: ownerID, EditorUserID: flatmateID, Revision: 1, ExpiresAt: storageNow().Add(time.Hour)}
	for want, mutate := range map[string]func(*GrantEditorCommand){
		"adminUserID":    func(c *GrantEditorCommand) { c.AdminUserID = "" },
		"editorUserID":   func(c *GrantEditorCommand) { c.EditorUserID = "a/b" },
		"grant revision": func(c *GrantEditorCommand) { c.Revision = 0 },
		"in the future":  func(c *GrantEditorCommand) { c.ExpiresAt = storageNow().Add(-time.Hour) },
	} {
		cmd := valid
		mutate(&cmd)
		_, err := service.GrantBillEditor(context.Background(), cmd)
		requireErrorContains(t, err, want)
	}
	_, err := service.ReadBill(context.Background(), ReadBillCommand{SpaceID: billSpaceID, ReaderUserID: ownerID})
	requireErrorContains(t, err, "billID")
	_, err = service.ReadBill(context.Background(), ReadBillCommand{SpaceID: billSpaceID, BillID: billID1})
	requireErrorContains(t, err, "readerUserID")
}

func TestPreparingAuthorityRequiresTheAuthenticatedRecorder(t *testing.T) {
	t.Parallel()
	db, _ := postedBill(t, electricityBill())
	a, operationKey := newCoreAuthorizer(t), billOperationKey(billSpaceID, billID1, 1)
	if auth, err := a.PreparePostBill(asUser(ownerID), db, billSpaceID, operationKey, ownerID); err != nil || auth.mode != AuthorityModeAdmin {
		t.Fatalf("owner's posting authority = %+v, err = %v", auth, err)
	}
	postBill := func(ctx context.Context, db dal.DB, spaceID, operationKey, actorID string) error {
		_, err := a.PreparePostBill(ctx, db, spaceID, operationKey, actorID)
		return err
	}
	save := func(db dal.DB, actorID string) error {
		_, err := a.PrepareSaveBill(asUser(ownerID), db, billSpaceID, actorID, "digest")
		return err
	}
	read := func(db dal.DB, actorID, action string) error {
		_, err := a.PrepareReadBills(asUser(ownerID), db, billSpaceID, actorID, action, "digest")
		return err
	}
	_, memberErr := a.PrepareMember(facade.NewContextWithUserID(context.Background(), ownerID), billSpaceID, ownerID, ActionSaveBill, "digest")
	errs := map[string]error{
		"post without a database":    postBill(asUser(ownerID), nil, billSpaceID, operationKey, ownerID),
		"post without an operation":  postBill(asUser(ownerID), db, billSpaceID, "", ownerID),
		"post as another user":       postBill(asUser(flatmateID), db, billSpaceID, operationKey, ownerID),
		"post of another recorder":   postBill(asUser(flatmateID), db, billSpaceID, operationKey, flatmateID),
		"save without a database":    save(nil, ownerID),
		"save as another user":       save(db, flatmateID),
		"read without a database":    read(nil, ownerID, ActionReadBill),
		"read as another user":       read(db, flatmateID, ActionReadBill),
		"read authority for a save":  read(db, ownerID, ActionSaveBill),
		"member authority to change": memberErr,
	}
	changeIntent(t, db, func(i *models4splitus.PostingIntent) { i.AuthorityMode = "superuser" })
	errs["post in an unknown mode"] = postBill(asUser(ownerID), db, billSpaceID, operationKey, ownerID)
	for name, err := range errs {
		if !errors.Is(err, ErrUnauthorized) {
			t.Errorf("%s: error = %v", name, err)
		}
	}
	if err := postBill(asUser(ownerID), db, billSpaceID, "unknown", ownerID); !record.IsNotFound(err) {
		t.Errorf("post of an unknown operation: error = %v", err)
	}
}

func TestAuthorizeBillMutationRejectsReservationsOfAnotherKind(t *testing.T) {
	t.Parallel()
	db := householdDB(t)
	a, core := newCoreAuthorizer(t), facade4spaceus.NewCapabilityAuthority()
	authorize := func(a *CoreAuthorizer, request AuthorizationRequest) (err error) {
		txErr := db.RunReadwriteTransaction(asUser(ownerID), func(ctx context.Context, tx dal.ReadwriteTransaction) error {
			err = a.AuthorizeBillMutation(ctx, tx, request)
			return nil
		})
		return errors.Join(err, txErr)
	}
	reserve := func(action, mode string, existing bool) AuthorizationRequest {
		ctx := facade.NewContextWithUserID(facade.WithSneatDB(context.Background(), db), ownerID)
		request := contract4spaceus.ReserveCapabilityRequest{SpaceID: billSpaceID, Capability: splitusCapability, Purpose: action, Stage: mode, CommandID: AuthorityCommandID(billSpaceID, ownerID, action, mode, 0), TTL: time.Minute}
		var reservation contract4spaceus.Reservation
		var err error
		if existing {
			reservation, err = core.ReserveExistingCapability(ctx, request)
		} else {
			reservation, err = core.ReserveRoleCapability(ctx, contract4spaceus.ReserveRoleCapabilityRequest{ReserveCapabilityRequest: request, RequiredRoles: adminRoles})
		}
		if err != nil {
			t.Fatal(err)
		}
		return AuthorizationRequest{SpaceID: billSpaceID, ActorID: ownerID, Action: action, PayloadDigest: mode, Authorization: Authorization{reservation: reservation, mode: mode}}
	}
	valid := reserve(ActionReadBill, AuthorityModeMember, true)
	if err := authorize(a, valid); err != nil {
		t.Fatalf("member read: %v", err)
	}
	otherMode := valid
	otherMode.Authorization.mode = AuthorityModeAdmin
	for name, err := range map[string]error{
		"no authorizer":                  authorize(nil, valid),
		"proof of another mode":          authorize(a, otherMode),
		"proof that enabled Splitus":     authorize(a, reserve(ActionPostBill, AuthorityModeEditor, false)),
		"editor who reads":               authorize(a, reserve(ActionReadBill, AuthorityModeEditor, true)),
		"editor without a grant":         authorize(a, reserve(ActionSaveBill, AuthorityModeEditor, true)),
		"member who saves":               authorize(a, reserve(ActionSaveBill, AuthorityModeMember, true)),
		"unknown mode":                   authorize(a, reserve(ActionReadBill, "superuser", true)),
		"administrator without the role": authorize(a, reserve(ActionReadBill, AuthorityModeAdmin, true)),
	} {
		if !errors.Is(err, ErrUnauthorized) {
			t.Errorf("%s: error = %v", name, err)
		}
	}
}
