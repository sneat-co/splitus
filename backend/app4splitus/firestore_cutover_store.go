package app4splitus

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"cloud.google.com/go/firestore"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const DefaultCutoverStatePath = "splitusOperations/cutover"

// FirestoreCutoverStateStore is the durable, linearizable one-writer authority
// shared by the legacy and Splitus runtimes. Every admitted mutation has a
// durable lease document so a crashed process blocks activation instead of
// silently disappearing from the in-flight count.
type FirestoreCutoverStateStore struct {
	client   *firestore.Client
	stateRef *firestore.DocumentRef
	now      func() time.Time
}

type firestoreCutoverState struct {
	Mode            CutoverMode `firestore:"mode"`
	Revision        int64       `firestore:"revision"`
	LegacyInFlight  int64       `firestore:"legacyInFlight"`
	SplitusInFlight int64       `firestore:"splitusInFlight"`
	UpdatedAt       time.Time   `firestore:"updatedAt"`
}

type firestoreWriterLeaseData struct {
	Writer        WriterID   `firestore:"writer"`
	Operation     string     `firestore:"operation"`
	StateRevision int64      `firestore:"stateRevision"`
	CreatedAt     time.Time  `firestore:"createdAt"`
	ReleasedAt    *time.Time `firestore:"releasedAt,omitempty"`
}

type firestoreWriterLease struct {
	store *FirestoreCutoverStateStore
	ref   *firestore.DocumentRef
}

var _ CutoverStateStore = (*FirestoreCutoverStateStore)(nil)
var _ WriterLease = (*firestoreWriterLease)(nil)

func NewFirestoreCutoverStateStore(client *firestore.Client, statePath string) (*FirestoreCutoverStateStore, error) {
	if client == nil {
		return nil, errors.New("firestore client is required")
	}
	if statePath == "" {
		statePath = DefaultCutoverStatePath
	}
	parts := strings.Split(statePath, "/")
	if len(parts)%2 != 0 || len(parts) == 0 {
		return nil, errors.New("cutover state path must identify a Firestore document")
	}
	for _, part := range parts {
		if part == "" {
			return nil, errors.New("cutover state path contains an empty segment")
		}
	}
	return &FirestoreCutoverStateStore{client: client, stateRef: client.Doc(statePath), now: time.Now}, nil
}

func (s *FirestoreCutoverStateStore) Read(ctx context.Context) (CutoverState, error) {
	snapshot, err := s.stateRef.Get(ctx)
	if status.Code(err) == codes.NotFound {
		return initialCutoverState(s.now()), nil
	}
	if err != nil {
		return CutoverState{}, err
	}
	return decodeFirestoreCutoverState(snapshot)
}

func (s *FirestoreCutoverStateStore) EnterWriter(ctx context.Context, writer WriterID, operation string) (lease WriterLease, err error) {
	if operation == "" {
		return nil, errors.New("mutation operation is required")
	}
	if writer != WriterLegacyDebtus && writer != WriterMigration && writer != WriterSplitus {
		return nil, fmt.Errorf("unknown Splitus writer %q", writer)
	}
	leaseRef := s.stateRef.Collection("leases").NewDoc()
	err = s.client.RunTransaction(ctx, func(ctx context.Context, tx *firestore.Transaction) error {
		state, exists, readErr := s.readTransactionState(ctx, tx)
		if readErr != nil {
			return readErr
		}
		if !writerAllowed(state.Mode, writer) {
			return ErrWriterDisabled
		}
		now := s.now().UTC()
		state.Revision++
		state.UpdatedAt = now
		switch writer {
		case WriterLegacyDebtus:
			state.LegacyInFlight++
		case WriterMigration, WriterSplitus:
			state.SplitusInFlight++
		}
		if err := writeTransactionState(tx, s.stateRef, state, exists); err != nil {
			return err
		}
		return tx.Create(leaseRef, firestoreWriterLeaseData{Writer: writer, Operation: operation, StateRevision: state.Revision, CreatedAt: now})
	})
	if err != nil {
		return nil, err
	}
	return &firestoreWriterLease{store: s, ref: leaseRef}, nil
}

func (s *FirestoreCutoverStateStore) Transition(ctx context.Context, expected CutoverState, target CutoverMode) (result CutoverState, err error) {
	err = s.client.RunTransaction(ctx, func(ctx context.Context, tx *firestore.Transaction) error {
		current, exists, readErr := s.readTransactionState(ctx, tx)
		if readErr != nil {
			return readErr
		}
		if !sameCutoverState(current, expected) {
			return ErrCutoverConflict
		}
		if err := validateCutoverTransition(current, target); err != nil {
			return err
		}
		current.Mode = target
		current.Revision++
		current.UpdatedAt = s.now().UTC()
		if err := writeTransactionState(tx, s.stateRef, current, exists); err != nil {
			return err
		}
		result = current
		return nil
	})
	return result, err
}

func (l *firestoreWriterLease) Release(ctx context.Context) error {
	if l == nil || l.store == nil || l.ref == nil {
		return errors.New("splitus writer lease is not configured")
	}
	return l.store.client.RunTransaction(ctx, func(ctx context.Context, tx *firestore.Transaction) error {
		leaseSnapshot, err := tx.Get(l.ref)
		if err != nil {
			return err
		}
		var data firestoreWriterLeaseData
		if err = leaseSnapshot.DataTo(&data); err != nil {
			return err
		}
		if data.ReleasedAt != nil {
			return nil
		}
		state, exists, err := l.store.readTransactionState(ctx, tx)
		if err != nil {
			return err
		}
		switch data.Writer {
		case WriterLegacyDebtus:
			if state.LegacyInFlight <= 0 {
				return errors.New("legacy in-flight lease count is corrupt")
			}
			state.LegacyInFlight--
		case WriterMigration, WriterSplitus:
			if state.SplitusInFlight <= 0 {
				return errors.New("splitus in-flight lease count is corrupt")
			}
			state.SplitusInFlight--
		default:
			return fmt.Errorf("writer lease contains unknown writer %q", data.Writer)
		}
		now := l.store.now().UTC()
		state.Revision++
		state.UpdatedAt = now
		data.ReleasedAt = &now
		if err = writeTransactionState(tx, l.store.stateRef, state, exists); err != nil {
			return err
		}
		return tx.Set(l.ref, data)
	})
}

func (s *FirestoreCutoverStateStore) readTransactionState(ctx context.Context, tx *firestore.Transaction) (CutoverState, bool, error) {
	snapshot, err := tx.Get(s.stateRef)
	if status.Code(err) == codes.NotFound {
		return initialCutoverState(s.now()), false, nil
	}
	if err != nil {
		return CutoverState{}, false, err
	}
	state, err := decodeFirestoreCutoverState(snapshot)
	return state, true, err
}

func initialCutoverState(now time.Time) CutoverState {
	return CutoverState{Mode: CutoverModeLegacy, Revision: 1, UpdatedAt: now.UTC()}
}

func decodeFirestoreCutoverState(snapshot *firestore.DocumentSnapshot) (CutoverState, error) {
	var stored firestoreCutoverState
	if err := snapshot.DataTo(&stored); err != nil {
		return CutoverState{}, err
	}
	state := CutoverState(stored)
	if state.Mode != CutoverModeLegacy && state.Mode != CutoverModePaused && state.Mode != CutoverModeSplitus {
		return CutoverState{}, fmt.Errorf("stored Splitus cutover mode %q is invalid", state.Mode)
	}
	if state.Revision <= 0 || state.LegacyInFlight < 0 || state.SplitusInFlight < 0 || state.UpdatedAt.IsZero() {
		return CutoverState{}, errors.New("stored Splitus cutover state is invalid")
	}
	return state, nil
}

func encodeFirestoreCutoverState(state CutoverState) firestoreCutoverState {
	return firestoreCutoverState(state)
}

func writeTransactionState(tx *firestore.Transaction, ref *firestore.DocumentRef, state CutoverState, exists bool) error {
	stored := encodeFirestoreCutoverState(state)
	if exists {
		return tx.Set(ref, stored)
	}
	return tx.Create(ref, stored)
}

func writerAllowed(mode CutoverMode, writer WriterID) bool {
	switch mode {
	case CutoverModeLegacy:
		return writer == WriterLegacyDebtus
	case CutoverModePaused:
		return writer == WriterMigration
	case CutoverModeSplitus:
		return writer == WriterSplitus
	default:
		return false
	}
}

func sameCutoverState(a, b CutoverState) bool {
	return a.Mode == b.Mode && a.Revision == b.Revision && a.LegacyInFlight == b.LegacyInFlight && a.SplitusInFlight == b.SplitusInFlight
}

func validateCutoverTransition(current CutoverState, target CutoverMode) error {
	allowed := current.Mode == CutoverModeLegacy && target == CutoverModePaused ||
		current.Mode == CutoverModePaused && (target == CutoverModeLegacy || target == CutoverModeSplitus) ||
		current.Mode == CutoverModeSplitus && target == CutoverModePaused
	if !allowed {
		return fmt.Errorf("%w: cannot transition from %s to %s", ErrCutoverConflict, current.Mode, target)
	}
	if target != CutoverModePaused && (current.LegacyInFlight != 0 || current.SplitusInFlight != 0) {
		return ErrQueuesNotDrained
	}
	return nil
}
