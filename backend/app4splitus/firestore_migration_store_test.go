package app4splitus

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"cloud.google.com/go/firestore"
)

func TestFirestoreMigrationStoreArchivesAndProtectsLegacyRecords(t *testing.T) {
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
	t.Cleanup(func() { _ = client.Close() })
	store, err := NewFirestoreMigrationStore(client)
	if err != nil {
		t.Fatal(err)
	}
	spaceID := fmt.Sprintf("splitusmigration%d", time.Now().UnixNano())
	service := &MigrationService{now: func() time.Time { return time.Date(2026, 9, 5, 20, 0, 0, 0, time.UTC) }}
	record, err := service.buildMigrationRecord(LegacyRecord{Kind: LegacyBillEntry, SpaceID: spaceID, LegacyID: "bill-1", LegacyCollection: "BillEntry", Status: "outstanding", Payload: []byte(`{"amount":100,"currency":"EUR"}`)})
	if err != nil {
		t.Fatal(err)
	}
	archiveRef := client.Doc(strings.TrimPrefix(record.TargetPath, "/"))
	nativeBillRef := client.Doc("spaces/" + spaceID + "/ext/splitus/bills/bill-1")
	t.Cleanup(func() {
		_, _ = archiveRef.Delete(context.Background())
		_, _ = nativeBillRef.Delete(context.Background())
	})

	state, actual, err := store.Inspect(ctx, record)
	if err != nil || state != ReconciliationMissing || actual != "" {
		t.Fatalf("missing inspection = %s %q, err=%v", state, actual, err)
	}
	disposition, actual, err := store.Apply(ctx, record)
	if err != nil || disposition != MigrationCreated || actual != "" {
		t.Fatalf("create = %s %q, err=%v", disposition, actual, err)
	}
	if _, err = nativeBillRef.Get(ctx); err == nil {
		t.Fatal("legacy archive migration wrote into the native bills collection")
	}
	disposition, actual, err = store.Apply(ctx, record)
	if err != nil || disposition != MigrationUnchanged || actual != record.SourceDigest {
		t.Fatalf("replay = %s %q, err=%v", disposition, actual, err)
	}
	updated := record
	updated.Payload = []byte(`{"amount":200,"currency":"EUR"}`)
	updated.SourceDigest = migrationDigest(updated)
	disposition, actual, err = store.Apply(ctx, updated)
	if err != nil || disposition != MigrationUpdated || actual != record.SourceDigest {
		t.Fatalf("owned update = %s %q, err=%v", disposition, actual, err)
	}
	if _, err = archiveRef.Update(ctx, []firestore.Update{{Path: "payload", Value: []byte(`{"tampered":true}`)}}); err != nil {
		t.Fatal(err)
	}
	disposition, actual, err = store.Apply(ctx, record)
	if err != nil || disposition != MigrationConflict || actual == "" {
		t.Fatalf("tampered update = %s %q, err=%v", disposition, actual, err)
	}
	state, actual, err = store.Inspect(ctx, record)
	if err != nil || state != ReconciliationDiverged || actual == "" {
		t.Fatalf("tampered inspection = %s %q, err=%v", state, actual, err)
	}
}
