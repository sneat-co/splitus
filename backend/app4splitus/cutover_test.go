package app4splitus

import (
	"context"
	"errors"
	"sync"
	"testing"
)

type testCutoverStore struct {
	mu    sync.Mutex
	state CutoverState
}

func (s *testCutoverStore) Read(context.Context) (CutoverState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state, nil
}

func (s *testCutoverStore) EnterWriter(_ context.Context, writer WriterID, _ string) (WriterLease, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	allowed := s.state.Mode == CutoverModeLegacy && writer == WriterLegacyDebtus || s.state.Mode == CutoverModePaused && writer == WriterMigration || s.state.Mode == CutoverModeSplitus && writer == WriterSplitus
	if !allowed {
		return nil, errors.New("writer is not active")
	}
	if writer == WriterLegacyDebtus {
		s.state.LegacyInFlight++
	} else {
		s.state.SplitusInFlight++
	}
	return &testWriterLease{store: s, writer: writer}, nil
}

func (s *testCutoverStore) Transition(_ context.Context, expected CutoverState, target CutoverMode) (CutoverState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.Mode != expected.Mode || s.state.Revision != expected.Revision {
		return CutoverState{}, ErrCutoverConflict
	}
	if (target == CutoverModeLegacy || target == CutoverModeSplitus) && (s.state.LegacyInFlight != 0 || s.state.SplitusInFlight != 0) {
		return CutoverState{}, ErrQueuesNotDrained
	}
	s.state.Mode = target
	s.state.Revision++
	return s.state, nil
}

type testWriterLease struct {
	store  *testCutoverStore
	writer WriterID
	once   sync.Once
}

func (l *testWriterLease) Release(context.Context) error {
	l.once.Do(func() {
		l.store.mu.Lock()
		defer l.store.mu.Unlock()
		if l.writer == WriterLegacyDebtus {
			l.store.state.LegacyInFlight--
		} else {
			l.store.state.SplitusInFlight--
		}
	})
	return nil
}

type testQueueDrain struct{ readiness QueueReadiness }

func (d testQueueDrain) Readiness(context.Context) (QueueReadiness, error) { return d.readiness, nil }

func TestCutoverGatePausesBothWritersUntilLegacyWorkAndQueuesDrain(t *testing.T) {
	ctx := context.Background()
	store := &testCutoverStore{state: CutoverState{Mode: CutoverModeLegacy, Revision: 7}}
	gate, err := NewCoordinatedWriterGate(store)
	if err != nil {
		t.Fatal(err)
	}
	legacyLease, err := gate.Enter(ctx, WriterLegacyDebtus, "bill.update")
	if err != nil {
		t.Fatal(err)
	}
	coordinator, err := NewCutoverCoordinator(store, testQueueDrain{readiness: QueueReadiness{Queues: []QueueStatus{{Name: "legacy-posting", Pending: 1}}}})
	if err != nil {
		t.Fatal(err)
	}
	paused, err := coordinator.Begin(ctx, CutoverState{Mode: CutoverModeLegacy, Revision: 7})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = gate.Enter(ctx, WriterLegacyDebtus, "bill.late-update"); !errors.Is(err, ErrWriterDisabled) {
		t.Fatalf("late legacy writer error = %v, want ErrWriterDisabled", err)
	}
	if _, err = gate.Enter(ctx, WriterSplitus, "bill.early-update"); !errors.Is(err, ErrWriterDisabled) {
		t.Fatalf("early Splitus writer error = %v, want ErrWriterDisabled", err)
	}
	if _, err = coordinator.ActivateSplitus(ctx, paused); !errors.Is(err, ErrQueuesNotDrained) {
		t.Fatalf("activate error = %v, want ErrQueuesNotDrained", err)
	}
	if err = legacyLease.Release(ctx); err != nil {
		t.Fatal(err)
	}
	coordinator.drains = []QueueDrain{testQueueDrain{}}
	migrationLease, err := gate.Enter(ctx, WriterMigration, "migration.apply")
	if err != nil {
		t.Fatal(err)
	}
	current, err := store.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = coordinator.ActivateSplitus(ctx, current); !errors.Is(err, ErrQueuesNotDrained) {
		t.Fatalf("activate during migration error = %v, want ErrQueuesNotDrained", err)
	}
	if err = migrationLease.Release(ctx); err != nil {
		t.Fatal(err)
	}
	current, err = store.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	active, err := coordinator.ActivateSplitus(ctx, current)
	if err != nil {
		t.Fatal(err)
	}
	if active.Mode != CutoverModeSplitus {
		t.Fatalf("mode = %q, want %q", active.Mode, CutoverModeSplitus)
	}
	if _, err = gate.Enter(ctx, WriterLegacyDebtus, "bill.old-update"); !errors.Is(err, ErrWriterDisabled) {
		t.Fatalf("legacy writer after activation error = %v", err)
	}
	lease, err := gate.Enter(ctx, WriterSplitus, "bill.new-update")
	if err != nil {
		t.Fatal(err)
	}
	if err = lease.Release(ctx); err != nil {
		t.Fatal(err)
	}
}
