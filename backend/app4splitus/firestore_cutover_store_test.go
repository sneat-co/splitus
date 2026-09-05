package app4splitus

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"cloud.google.com/go/firestore"
)

func TestFirestoreCutoverStateStoreLifecycle(t *testing.T) {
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
	statePath := fmt.Sprintf("splitusOperations/cutover-%d", time.Now().UnixNano())
	store, err := NewFirestoreCutoverStateStore(client, statePath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		iter := store.stateRef.Collection("leases").Documents(context.Background())
		for {
			doc, nextErr := iter.Next()
			if nextErr != nil {
				break
			}
			_, _ = doc.Ref.Delete(context.Background())
		}
		_, _ = store.stateRef.Delete(context.Background())
	})

	initial, err := store.Read(ctx)
	if err != nil || initial.Mode != CutoverModeLegacy || initial.Revision != 1 {
		t.Fatalf("initial state = %+v, err=%v", initial, err)
	}
	legacyLease, err := store.EnterWriter(ctx, WriterLegacyDebtus, "legacy.bill.update")
	if err != nil {
		t.Fatal(err)
	}
	withLegacy, err := store.Read(ctx)
	if err != nil || withLegacy.LegacyInFlight != 1 || withLegacy.Revision != 2 {
		t.Fatalf("legacy admission = %+v, err=%v", withLegacy, err)
	}
	coordinator, err := NewCutoverCoordinator(store)
	if err != nil {
		t.Fatal(err)
	}
	paused, err := coordinator.Begin(ctx, withLegacy)
	if err != nil || paused.Mode != CutoverModePaused || paused.LegacyInFlight != 1 {
		t.Fatalf("paused state = %+v, err=%v", paused, err)
	}
	if _, err = store.EnterWriter(ctx, WriterLegacyDebtus, "late legacy write"); !errors.Is(err, ErrWriterDisabled) {
		t.Fatalf("late legacy admission = %v", err)
	}
	if _, err = store.EnterWriter(ctx, WriterSplitus, "early Splitus write"); !errors.Is(err, ErrWriterDisabled) {
		t.Fatalf("early Splitus admission = %v", err)
	}
	migrationLease, err := store.EnterWriter(ctx, WriterMigration, "legacy archive migration")
	if err != nil {
		t.Fatal(err)
	}
	readiness, err := coordinator.Readiness(ctx)
	if err != nil || readiness.Ready || readiness.State.LegacyInFlight != 1 || readiness.State.SplitusInFlight != 1 {
		t.Fatalf("busy readiness = %+v, err=%v", readiness, err)
	}
	if err = migrationLease.Release(ctx); err != nil {
		t.Fatal(err)
	}
	if err = legacyLease.Release(ctx); err != nil {
		t.Fatal(err)
	}
	ready, err := coordinator.Readiness(ctx)
	if err != nil || !ready.Ready {
		t.Fatalf("drained readiness = %+v, err=%v", ready, err)
	}
	beforeReplay := ready.State.Revision
	if err = legacyLease.Release(ctx); err != nil {
		t.Fatal(err)
	}
	afterReplay, err := store.Read(ctx)
	if err != nil || afterReplay.Revision != beforeReplay {
		t.Fatalf("lease replay changed state = %+v, err=%v", afterReplay, err)
	}
	active, err := coordinator.ActivateSplitus(ctx, ready.State)
	if err != nil || active.Mode != CutoverModeSplitus {
		t.Fatalf("active state = %+v, err=%v", active, err)
	}
	if _, err = store.EnterWriter(ctx, WriterLegacyDebtus, "legacy write after cutover"); !errors.Is(err, ErrWriterDisabled) {
		t.Fatalf("legacy admission after cutover = %v", err)
	}
	splitusLease, err := store.EnterWriter(ctx, WriterSplitus, "splitus.bill.update")
	if err != nil {
		t.Fatal(err)
	}
	activeWithLease, err := store.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pausedAgain, err := store.Transition(ctx, activeWithLease, CutoverModePaused)
	if err != nil || pausedAgain.Mode != CutoverModePaused || pausedAgain.SplitusInFlight != 1 {
		t.Fatalf("paused rollback state = %+v, err=%v", pausedAgain, err)
	}
	if _, err = store.Transition(ctx, pausedAgain, CutoverModeLegacy); !errors.Is(err, ErrQueuesNotDrained) {
		t.Fatalf("activation with live lease = %v", err)
	}
	if err = splitusLease.Release(ctx); err != nil {
		t.Fatal(err)
	}
	drainedRollback, err := store.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	legacyAgain, err := coordinator.AbortToLegacy(ctx, drainedRollback)
	if err != nil || legacyAgain.Mode != CutoverModeLegacy {
		t.Fatalf("legacy rollback = %+v, err=%v", legacyAgain, err)
	}
}
