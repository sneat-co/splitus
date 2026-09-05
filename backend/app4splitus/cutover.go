package app4splitus

import (
	"context"
	"errors"
	"fmt"
	"time"
)

type WriterID string

const (
	WriterLegacyDebtus WriterID = "legacy-debtus"
	WriterMigration    WriterID = "migration"
	WriterSplitus      WriterID = "splitus"
)

type CutoverMode string

const (
	CutoverModeLegacy  CutoverMode = "legacy"
	CutoverModePaused  CutoverMode = "paused"
	CutoverModeSplitus CutoverMode = "splitus"
)

var (
	ErrWriterDisabled   = errors.New("splitus mutation writer is disabled by cutover gate")
	ErrCutoverConflict  = errors.New("splitus cutover state changed concurrently")
	ErrQueuesNotDrained = errors.New("splitus mutation queues are not drained")
)

type CutoverState struct {
	Mode           CutoverMode
	Revision       int64
	LegacyInFlight int64
	// SplitusInFlight also counts migration leases while the mode is paused.
	// Activation must therefore observe it at zero in the final state transition.
	SplitusInFlight int64
	UpdatedAt       time.Time
}

// WriterLease represents one mutation admitted atomically with the durable
// cutover state. Release must be idempotent. A state-store adapter must prevent
// Transition from activating either runtime while any legacy, migration, or
// Splitus lease remains in flight. A paused-to-Splitus transition must check
// zero in-flight leases in the same atomic operation as the mode change.
type WriterLease interface {
	Release(context.Context) error
}

// CutoverStateStore is the durable one-writer authority shared by the legacy
// and Splitus deployments during cutover. EnterWriter and Transition must be
// linearizable against each other; that property closes the check-then-write
// race that a read-only feature flag would leave open.
type CutoverStateStore interface {
	Read(context.Context) (CutoverState, error)
	EnterWriter(context.Context, WriterID, string) (WriterLease, error)
	Transition(context.Context, CutoverState, CutoverMode) (CutoverState, error)
}

type WriterGate interface {
	Enter(context.Context, WriterID, string) (WriterLease, error)
}

type splitusOnlyGate struct{}

func (splitusOnlyGate) Enter(_ context.Context, writer WriterID, _ string) (WriterLease, error) {
	if writer != WriterSplitus && writer != WriterMigration {
		return nil, ErrWriterDisabled
	}
	return noOpWriterLease{}, nil
}

type noOpWriterLease struct{}

func (noOpWriterLease) Release(context.Context) error { return nil }

type CoordinatedWriterGate struct {
	store CutoverStateStore
}

func NewCoordinatedWriterGate(store CutoverStateStore) (*CoordinatedWriterGate, error) {
	if store == nil {
		return nil, errors.New("cutover state store is required")
	}
	return &CoordinatedWriterGate{store: store}, nil
}

func (g *CoordinatedWriterGate) Enter(ctx context.Context, writer WriterID, operation string) (WriterLease, error) {
	if g == nil || g.store == nil {
		return nil, errors.New("cutover writer gate is not configured")
	}
	if writer != WriterLegacyDebtus && writer != WriterMigration && writer != WriterSplitus {
		return nil, fmt.Errorf("unknown Splitus writer %q", writer)
	}
	if operation == "" {
		return nil, errors.New("mutation operation is required")
	}
	lease, err := g.store.EnterWriter(ctx, writer, operation)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrWriterDisabled, err)
	}
	if lease == nil {
		return nil, errors.New("cutover state store returned a nil writer lease")
	}
	return lease, nil
}

// QueueDrain exposes every asynchronous source that can still commit a legacy
// or Splitus mutation after writers are paused.
type QueueDrain interface {
	Readiness(context.Context) (QueueReadiness, error)
}

type QueueStatus struct {
	Name       string
	Pending    int64
	InFlight   int64
	OldestAge  time.Duration
	Diagnostic string
}

type QueueReadiness struct {
	Queues []QueueStatus
}

func (r QueueReadiness) Ready() bool {
	for _, queue := range r.Queues {
		if queue.Pending != 0 || queue.InFlight != 0 {
			return false
		}
	}
	return true
}

type CutoverReadiness struct {
	State CutoverState
	Queue QueueReadiness
	Ready bool
}

type CutoverCoordinator struct {
	store  CutoverStateStore
	drains []QueueDrain
}

func NewCutoverCoordinator(store CutoverStateStore, drains ...QueueDrain) (*CutoverCoordinator, error) {
	if store == nil {
		return nil, errors.New("cutover state store is required")
	}
	for i, drain := range drains {
		if drain == nil {
			return nil, fmt.Errorf("queue drain %d is nil", i)
		}
	}
	return &CutoverCoordinator{store: store, drains: append([]QueueDrain(nil), drains...)}, nil
}

// Begin pauses admission for both writers before queue drain is evaluated.
// Mutations admitted before the transition remain visible as in-flight leases.
func (c *CutoverCoordinator) Begin(ctx context.Context, expected CutoverState) (CutoverState, error) {
	if expected.Mode != CutoverModeLegacy {
		return CutoverState{}, fmt.Errorf("%w: begin requires legacy mode", ErrCutoverConflict)
	}
	return c.store.Transition(ctx, expected, CutoverModePaused)
}

func (c *CutoverCoordinator) Readiness(ctx context.Context) (CutoverReadiness, error) {
	state, err := c.store.Read(ctx)
	if err != nil {
		return CutoverReadiness{}, err
	}
	result := CutoverReadiness{State: state}
	for _, drain := range c.drains {
		readiness, drainErr := drain.Readiness(ctx)
		if drainErr != nil {
			return CutoverReadiness{}, drainErr
		}
		result.Queue.Queues = append(result.Queue.Queues, readiness.Queues...)
	}
	result.Ready = state.Mode == CutoverModePaused && state.LegacyInFlight == 0 && state.SplitusInFlight == 0 && result.Queue.Ready()
	return result, nil
}

func (c *CutoverCoordinator) ActivateSplitus(ctx context.Context, expectedPaused CutoverState) (CutoverState, error) {
	readiness, err := c.Readiness(ctx)
	if err != nil {
		return CutoverState{}, err
	}
	if readiness.State.Mode != expectedPaused.Mode || readiness.State.Revision != expectedPaused.Revision {
		return CutoverState{}, ErrCutoverConflict
	}
	if !readiness.Ready {
		return CutoverState{}, ErrQueuesNotDrained
	}
	return c.store.Transition(ctx, expectedPaused, CutoverModeSplitus)
}

func (c *CutoverCoordinator) AbortToLegacy(ctx context.Context, expectedPaused CutoverState) (CutoverState, error) {
	if expectedPaused.Mode != CutoverModePaused {
		return CutoverState{}, fmt.Errorf("%w: abort requires paused mode", ErrCutoverConflict)
	}
	return c.store.Transition(ctx, expectedPaused, CutoverModeLegacy)
}
