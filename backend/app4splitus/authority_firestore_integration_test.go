package app4splitus

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"cloud.google.com/go/firestore"
	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/dalgo2firestore"
	"github.com/dal-go/record"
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

func TestFirestoreCoreAuthorityEditorGrantAndRevocation(t *testing.T) {
	host := os.Getenv("FIRESTORE_EMULATOR_HOST")
	if host == "" {
		t.Skip("set FIRESTORE_EMULATOR_HOST to a local emulator")
	}
	if !strings.HasPrefix(host, "127.0.0.1:") && !strings.HasPrefix(host, "localhost:") {
		t.Fatal("refusing non-local Firestore emulator")
	}
	ctx := context.Background()
	client, err := firestore.NewClient(ctx, "demo-local-sneat-app")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Errorf("close client: %v", err)
		}
	})
	db := dalgo2firestore.NewDatabase("(default)", client)
	spaceID := coretypes.SpaceID(fmt.Sprintf("splitusauth%d", time.Now().UnixNano()))
	adminID, editorID := "admin-user", "editor-user"
	t.Cleanup(func() {
		for _, path := range []string{"spaces/" + string(spaceID), "users/" + adminID, "users/" + editorID} {
			if _, err := client.Doc(path).Delete(context.Background()); err != nil {
				t.Errorf("cleanup %s: %v", path, err)
			}
		}
		for _, collection := range []string{"spaces/" + string(spaceID) + "/_capabilityReservations", "spaces/" + string(spaceID) + "/ext/splitus/billEditorGrants", "spaces/" + string(spaceID) + "/ext/splitus/bills", "spaces/" + string(spaceID) + "/ext/splitus/allocationRevisions", "spaces/" + string(spaceID) + "/ext/splitus/postingIntents"} {
			iter := client.Collection(collection).Documents(context.Background())
			for {
				doc, e := iter.Next()
				if e != nil {
					break
				}
				if _, e = doc.Ref.Delete(context.Background()); e != nil {
					t.Errorf("cleanup %s: %v", doc.Ref.Path, e)
				}
			}
		}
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
	if err != nil || grantReplay != grant {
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
	grantPath := "spaces/" + string(spaceID) + "/ext/splitus/billEditorGrants/" + dal4splitus.BillEditorGrantKey(string(spaceID), editorID).ID.(string)
	if _, err = client.Doc(grantPath).Update(ctx, []firestore.Update{{Path: "expiresAt", Value: now.Add(-time.Minute)}}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.SaveBill(editorRequestCtx, cmd); err == nil {
		t.Fatal("expired editor grant unexpectedly authorized a bill")
	}
	if _, err = client.Doc(grantPath).Update(ctx, []firestore.Update{{Path: "expiresAt", Value: expires}}); err != nil {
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
	if _, err = client.Doc(grantPath).Update(ctx, []firestore.Update{{Path: "spaceID", Value: "other-space"}}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.RevokeBillEditor(adminCtx, revokeCmd); err == nil {
		t.Fatal("mismatched stored grant replay accepted")
	}
	if _, err = client.Doc(grantPath).Update(ctx, []firestore.Update{{Path: "spaceID", Value: string(spaceID)}}); err != nil {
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
	if _, err = client.Doc("spaces/"+string(spaceID)).Update(ctx, []firestore.Update{{Path: "modules", Value: []string{}}}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.ReadBill(editorRequestCtx, readCmd); err == nil {
		t.Fatal("disabled Splitus module unexpectedly permitted a read")
	}
	if _, err = client.Doc("spaces/"+string(spaceID)).Update(ctx, []firestore.Update{{Path: "modules", Value: []string{splitusCapability}}}); err != nil {
		t.Fatal(err)
	}
	// A valid reservation cannot survive removal from the household.
	if _, err = client.Doc("spaces/"+string(spaceID)).Update(ctx, []firestore.Update{{Path: "userIDs", Value: []string{adminID}}}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.ReadBill(editorRequestCtx, readCmd); err == nil {
		t.Fatal("removed member unexpectedly read a bill")
	}
}
