package app4splitus

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/dal-go/record/update"
	"github.com/sneat-co/sneat-core-modules/spaceus/contract4spaceus"
	"github.com/sneat-co/sneat-core-modules/spaceus/dbo4spaceus"
	"github.com/sneat-co/sneat-core-modules/spaceus/facade4spaceus"
	"github.com/sneat-co/sneat-core-modules/userus/dbo4userus"
	"github.com/sneat-co/sneat-ext-contracts/contactus/contactusmodels/briefs4contactus"
	"github.com/sneat-co/sneat-ext-contracts/contactus/contactusmodels/const4contactus"
	"github.com/sneat-co/sneat-go-core/coretypes"
	"github.com/sneat-co/sneat-go-core/facade"
	"github.com/sneat-co/sneat-go-core/models/dbmodels"
	"github.com/sneat-co/splitus/backend/dal4splitus"
	"github.com/sneat-co/splitus/backend/models4splitus"
	"github.com/strongo/strongoapp/person"
)

func TestDalgoCoreAuthorityEditorGrantAndRevocation(t *testing.T) {
	ctx, db := newTestDALgoDB(t)
	spaceID := coretypes.SpaceID(fmt.Sprintf("splitusauth%d", time.Now().UnixNano()))
	adminID, editorID := "admin-user", "editor-user"
	t.Cleanup(func() {
		spaceKey := dbo4spaceus.NewSpaceKey(spaceID)
		extensionKey := dbo4spaceus.NewSpaceModuleKey(spaceID, coretypes.ExtID("splitus"))
		deleteDALgoCollection(t, db, dal.NewCollectionRef("_capabilityReservations", "", spaceKey))
		for _, collection := range []string{models4splitus.BillEditorGrantsCollection, models4splitus.BillsCollection, models4splitus.AllocationRevisionsCollection, models4splitus.PostingIntentsCollection} {
			deleteDALgoCollection(t, db, dal.NewCollectionRef(collection, "", extensionKey))
		}
		deleteDALgoKeys(t, db, spaceKey, dbo4userus.NewUserKey(adminID), dbo4userus.NewUserKey(editorID))
	})
	now := time.Now().UTC()
	space := dbo4spaceus.NewSpaceEntry(spaceID)
	space.Data.Type, space.Data.Status, space.Data.Title = coretypes.SpaceTypeGroup, dbmodels.StatusActive, "Housemates"
	space.Data.UserIDs, space.Data.Modules = []string{adminID, editorID}, nil
	space.Data.CreatedAt, space.Data.CreatedBy, space.Data.UpdatedAt, space.Data.UpdatedBy, space.Data.Version = now, adminID, now, adminID, 1
	admin := dbo4userus.NewUserEntry(adminID)
	admin.Data.CreatedAt, admin.Data.CreatedBy = now, adminID
	admin.Data.ContactBase = briefs4contactus.ContactBase{ContactBrief: briefs4contactus.ContactBrief{Type: briefs4contactus.ContactTypePerson, Gender: "unknown", AgeGroup: "unknown", Names: &person.NameFields{FirstName: "Admin", FullName: "Admin User"}}, Status: dbmodels.StatusActive}
	admin.Data.Created = dbmodels.CreatedInfo{Client: dbmodels.RemoteClientInfo{HostOrApp: "integration-test", RemoteAddr: "127.0.0.1"}}
	admin.Data.WithPreferredLocale = dbmodels.WithPreferredLocale{PreferredLocale: "en-US"}
	admin.Data.Spaces = map[string]*dbo4userus.UserSpaceBrief{string(spaceID): {SpaceBrief: space.Data.SpaceBrief, UserContactID: "admin-contact", Roles: []string{const4contactus.SpaceMemberRoleAdmin}}}
	admin.Data.SpaceIDs = []string{string(spaceID)}
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.InsertMulti(ctx, []record.Record{space.Record, admin.Record})
	}); err != nil {
		t.Fatal(err)
	}
	core := facade4spaceus.NewCapabilityAuthority()
	authorizer, err := NewCoreAuthorizer(core)
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewService(db, authorizer, &lostReplyProvider{})
	if err != nil {
		t.Fatal(err)
	}
	adminAuthorityCtx := facade.NewContextWithUserID(facade.WithSneatDB(ctx, db), adminID)
	editorAuthorityCtx := facade.NewContextWithUserID(facade.WithSneatDB(ctx, db), editorID)
	adminCtx := facade.NewContextWithUserID(ctx, adminID)
	editorRequestCtx := facade.NewContextWithUserID(ctx, editorID)
	bootstrap := SaveBillCommand{SpaceID: string(spaceID), BillID: "first-owner-bill", Currency: "EUR", TotalMinor: 100, RecorderUserID: adminID, Revision: 1, Participants: []models4splitus.ParticipantAllocation{{ContactID: "admin-contact", PaidMinor: 100, OwesMinor: 50}, {ContactID: "editor-contact", OwesMinor: 50}}}
	bootstrapRevision, _, err := buildRevision(bootstrap)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = authorizer.PrepareAdmin(adminAuthorityCtx, spaceID, adminID, ActionSaveBill, bootstrapRevision.AllocationDigest); err == nil {
		t.Fatal("ordinary admin reservation enabled a missing Splitus capability")
	}
	bootstrap.Authorization, err = authorizer.PrepareSaveBill(adminCtx, db, string(spaceID), adminID, bootstrapRevision.AllocationDigest)
	if err != nil {
		t.Fatalf("prepare first owner bill: %v", err)
	}
	if _, err = service.SaveBill(adminCtx, bootstrap); err != nil {
		t.Fatalf("save first owner bill: %v", err)
	}
	storedSpace := dbo4spaceus.NewSpaceEntry(spaceID)
	if err = db.Get(ctx, storedSpace.Record); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(storedSpace.Data.Modules, splitusCapability) {
		t.Fatalf("first owner bill did not enable Splitus: modules=%v", storedSpace.Data.Modules)
	}
	expires := now.Add(time.Hour)
	roguePayload := EditorGrantPayloadDigest(string(spaceID), editorID, 99, expires)
	rogueReservation, err := core.ReserveExistingCapability(adminAuthorityCtx, contract4spaceus.ReserveCapabilityRequest{SpaceID: spaceID, Capability: splitusCapability, Purpose: ActionGrantEditor, Stage: AuthorityModeAdmin, CommandID: AuthorityCommandID(string(spaceID), adminID, ActionGrantEditor, roguePayload, 0), TTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	rogueAuth := Authorization{reservation: rogueReservation, mode: AuthorityModeAdmin}
	if _, err = service.GrantBillEditor(adminCtx, GrantEditorCommand{SpaceID: string(spaceID), AdminUserID: adminID, EditorUserID: editorID, Revision: 99, ExpiresAt: expires, Authorization: rogueAuth}); err == nil {
		t.Fatal("membership-only reservation escalated to admin")
	}
	if _, err = authorizer.PrepareEditor(editorAuthorityCtx, spaceID, editorID, ActionGrantEditor, roguePayload, 1); err == nil {
		t.Fatal("editor authority prepared an admin action")
	}
	grantPayload := EditorGrantPayloadDigest(string(spaceID), editorID, 1, expires)
	grantAuth, err := authorizer.PrepareAdmin(adminAuthorityCtx, spaceID, adminID, ActionGrantEditor, grantPayload)
	if err != nil {
		t.Fatal(err)
	}
	grantCmd := GrantEditorCommand{SpaceID: string(spaceID), AdminUserID: adminID, EditorUserID: editorID, Revision: 1, ExpiresAt: expires, Authorization: grantAuth}
	if _, err = service.GrantBillEditor(ctx, grantCmd); err == nil {
		t.Fatal("empty authenticated context reused admin proof")
	}
	if _, err = service.GrantBillEditor(editorRequestCtx, grantCmd); err == nil {
		t.Fatal("wrong authenticated context reused admin proof")
	}
	grant, err := service.GrantBillEditor(adminCtx, grantCmd)
	if err != nil || grant.UserID != editorID {
		t.Fatalf("grant editor: grant=%+v err=%v", grant, err)
	}
	grantReplay, err := service.GrantBillEditor(adminCtx, grantCmd)
	if err != nil || grantReplay.SpaceID != grant.SpaceID || grantReplay.UserID != grant.UserID || grantReplay.Revision != grant.Revision || grantReplay.GrantedByUserID != grant.GrantedByUserID || grantReplay.RevokedAt != nil {
		t.Fatalf("lost-reply grant replay: grant=%+v err=%v", grantReplay, err)
	}
	outsiderPayload := EditorGrantPayloadDigest(string(spaceID), "not-a-member", 1, expires)
	outsiderAuth, err := authorizer.PrepareAdmin(adminAuthorityCtx, spaceID, adminID, ActionGrantEditor, outsiderPayload)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.GrantBillEditor(adminCtx, GrantEditorCommand{SpaceID: string(spaceID), AdminUserID: adminID, EditorUserID: "not-a-member", Revision: 1, ExpiresAt: expires, Authorization: outsiderAuth}); err == nil {
		t.Fatal("non-member received editor grant")
	}
	cmd := SaveBillCommand{SpaceID: string(spaceID), BillID: "bill-authorized", Currency: "EUR", TotalMinor: 100, RecorderUserID: editorID, Revision: 1, Participants: []models4splitus.ParticipantAllocation{{ContactID: "payer", PaidMinor: 100, OwesMinor: 50}, {ContactID: "debtor", OwesMinor: 50}}}
	revision, saveRequest, err := buildRevision(cmd)
	if err != nil {
		t.Fatal(err)
	}
	editorAuth, err := authorizer.PrepareEditor(editorAuthorityCtx, spaceID, editorID, ActionSaveBill, revision.AllocationDigest, 1)
	if err != nil {
		t.Fatal(err)
	}
	cmd.Authorization = editorAuth
	if _, err = service.SaveBill(ctx, cmd); err == nil {
		t.Fatal("empty authenticated context reused editor proof")
	}
	if _, err = service.SaveBill(adminCtx, cmd); err == nil {
		t.Fatal("wrong authenticated context reused editor proof")
	}
	tampered := cmd
	tampered.Title = "Changed payload"
	if _, err = service.SaveBill(editorRequestCtx, tampered); err == nil {
		t.Fatal("changed payload reused authority proof")
	}
	grantKey := dal4splitus.BillEditorGrantKey(string(spaceID), editorID)
	if err = updateDALgo(ctx, db, grantKey, update.ByFieldName("expiresAt", now.Add(-time.Minute))); err != nil {
		t.Fatal(err)
	}
	if _, err = service.SaveBill(editorRequestCtx, cmd); err == nil {
		t.Fatal("expired editor grant unexpectedly authorized a bill")
	}
	if err = updateDALgo(ctx, db, grantKey, update.ByFieldName("expiresAt", expires)); err != nil {
		t.Fatal(err)
	}
	if _, err = service.SaveBill(editorRequestCtx, cmd); err != nil {
		t.Fatalf("editor save: %v", err)
	}
	storedIntent := loadIntent(t, ctx, db, string(spaceID), saveRequest.OperationKey)
	postAuth, err := authorizer.PreparePostBill(editorAuthorityCtx, db, string(spaceID), storedIntent.OperationKey, editorID)
	if err != nil || postAuth.mode != AuthorityModeEditor || postAuth.grantRevision != 1 {
		t.Fatalf("prepare durable worker authority: mode=%q revision=%d err=%v", postAuth.mode, postAuth.grantRevision, err)
	}
	readAuth, err := authorizer.PrepareMember(editorAuthorityCtx, spaceID, editorID, ActionReadBill, BillReadPayloadDigest(string(spaceID), cmd.BillID))
	if err != nil {
		t.Fatal(err)
	}
	if got, readErr := service.ReadBill(editorRequestCtx, ReadBillCommand{SpaceID: string(spaceID), BillID: cmd.BillID, ReaderUserID: editorID, Authorization: readAuth}); readErr != nil || got.BillID != cmd.BillID {
		t.Fatalf("member read: bill=%+v err=%v", got, readErr)
	}
	if _, readErr := service.ReadBill(ctx, ReadBillCommand{SpaceID: string(spaceID), BillID: cmd.BillID, ReaderUserID: editorID, Authorization: readAuth}); readErr == nil {
		t.Fatal("empty authenticated context reused read proof")
	}
	revokePayload := EditorGrantPayloadDigest(string(spaceID), editorID, 2, expires)
	revokeAuth, err := authorizer.PrepareAdmin(adminAuthorityCtx, spaceID, adminID, ActionRevokeEditor, revokePayload)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.RevokeBillEditor(editorRequestCtx, GrantEditorCommand{SpaceID: string(spaceID), AdminUserID: adminID, EditorUserID: editorID, Revision: 2, ExpiresAt: expires, Authorization: revokeAuth}); err == nil {
		t.Fatal("wrong authenticated context reused revoke proof")
	}
	revokeCmd := GrantEditorCommand{SpaceID: string(spaceID), AdminUserID: adminID, EditorUserID: editorID, Revision: 2, ExpiresAt: expires, Authorization: revokeAuth}
	revoked, err := service.RevokeBillEditor(adminCtx, revokeCmd)
	if err != nil {
		t.Fatal(err)
	}
	revokedReplay, err := service.RevokeBillEditor(adminCtx, revokeCmd)
	if err != nil || revoked.RevokedAt == nil || revokedReplay.RevokedAt == nil || !revokedReplay.RevokedAt.Equal(*revoked.RevokedAt) {
		t.Fatalf("lost-reply revoke replay: first=%+v replay=%+v err=%v", revoked, revokedReplay, err)
	}
	if err = updateDALgo(ctx, db, grantKey, update.ByFieldName("spaceID", "other-space")); err != nil {
		t.Fatal(err)
	}
	if _, err = service.RevokeBillEditor(adminCtx, revokeCmd); err == nil {
		t.Fatal("mismatched stored grant replay accepted")
	}
	if err = updateDALgo(ctx, db, grantKey, update.ByFieldName("spaceID", string(spaceID))); err != nil {
		t.Fatal(err)
	}
	second := cmd
	second.BillID = "bill-revoked-editor"
	secondRevision, _, err := buildRevision(second)
	if err != nil {
		t.Fatal(err)
	}
	secondAuth, err := authorizer.PrepareEditor(editorAuthorityCtx, spaceID, editorID, ActionSaveBill, secondRevision.AllocationDigest, 1)
	if err != nil {
		t.Fatal(err)
	}
	second.Authorization = secondAuth
	if _, err = service.SaveBill(editorRequestCtx, second); err == nil {
		t.Fatal("revoked editor unexpectedly wrote a bill")
	}
	readCmd := ReadBillCommand{SpaceID: string(spaceID), BillID: cmd.BillID, ReaderUserID: editorID, Authorization: readAuth}
	if err = updateDALgo(ctx, db, dbo4spaceus.NewSpaceKey(spaceID), update.ByFieldName("modules", []string{})); err != nil {
		t.Fatal(err)
	}
	if _, err = service.ReadBill(editorRequestCtx, readCmd); err == nil {
		t.Fatal("disabled Splitus module unexpectedly permitted a read")
	}
	if err = updateDALgo(ctx, db, dbo4spaceus.NewSpaceKey(spaceID), update.ByFieldName("modules", []string{splitusCapability})); err != nil {
		t.Fatal(err)
	}
	// A valid reservation cannot survive removal from the household.
	if err = updateDALgo(ctx, db, dbo4spaceus.NewSpaceKey(spaceID), update.ByFieldName("userIDs", []string{adminID})); err != nil {
		t.Fatal(err)
	}
	if _, err = service.ReadBill(editorRequestCtx, readCmd); err == nil {
		t.Fatal("removed member unexpectedly read a bill")
	}
}
