package app4splitus

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"cloud.google.com/go/firestore"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// FirestoreMigrationStore archives canonicalized legacy source records in the
// space-bounded legacy collections returned by SplitusTargetPath. It refuses
// to overwrite native or externally modified data.
type FirestoreMigrationStore struct {
	client *firestore.Client
}

var _ MigrationStore = (*FirestoreMigrationStore)(nil)

func NewFirestoreMigrationStore(client *firestore.Client) (*FirestoreMigrationStore, error) {
	if client == nil {
		return nil, errors.New("firestore client is required")
	}
	return &FirestoreMigrationStore{client: client}, nil
}

func (s *FirestoreMigrationStore) Inspect(ctx context.Context, candidate MigrationRecord) (ReconciliationState, string, error) {
	ref, err := s.recordRef(candidate)
	if err != nil {
		return "", "", err
	}
	snapshot, err := ref.Get(ctx)
	if status.Code(err) == codes.NotFound {
		return ReconciliationMissing, "", nil
	}
	if err != nil {
		return "", "", err
	}
	existing, owned := decodeOwnedMigrationRecord(snapshot, candidate)
	if !owned {
		return ReconciliationDiverged, snapshotDigest(snapshot), nil
	}
	if existing.SourceDigest == candidate.SourceDigest {
		return ReconciliationIdentical, existing.SourceDigest, nil
	}
	return ReconciliationDiverged, existing.SourceDigest, nil
}

func (s *FirestoreMigrationStore) Apply(ctx context.Context, candidate MigrationRecord) (disposition MigrationDisposition, actual string, err error) {
	ref, err := s.recordRef(candidate)
	if err != nil {
		return "", "", err
	}
	err = s.client.RunTransaction(ctx, func(ctx context.Context, tx *firestore.Transaction) error {
		snapshot, getErr := tx.Get(ref)
		if status.Code(getErr) == codes.NotFound {
			disposition = MigrationCreated
			return tx.Create(ref, candidate)
		}
		if getErr != nil {
			return getErr
		}
		existing, owned := decodeOwnedMigrationRecord(snapshot, candidate)
		if !owned {
			disposition = MigrationConflict
			actual = snapshotDigest(snapshot)
			return nil
		}
		actual = existing.SourceDigest
		if existing.SourceDigest == candidate.SourceDigest {
			disposition = MigrationUnchanged
			return nil
		}
		disposition = MigrationUpdated
		return tx.Set(ref, candidate)
	})
	return disposition, actual, err
}

func (s *FirestoreMigrationStore) recordRef(candidate MigrationRecord) (*firestore.DocumentRef, error) {
	expected, err := SplitusTargetPath(candidate.SpaceID, candidate.Kind, candidate.LegacyID)
	if err != nil {
		return nil, err
	}
	if candidate.TargetPath != expected {
		return nil, fmt.Errorf("migration target %q does not match expected path %q", candidate.TargetPath, expected)
	}
	if candidate.SourceDigest == "" || candidate.SourceDigest != migrationDigest(candidate) {
		return nil, errors.New("migration source digest is missing or invalid")
	}
	return s.client.Doc(strings.TrimPrefix(expected, "/")), nil
}

func decodeOwnedMigrationRecord(snapshot *firestore.DocumentSnapshot, candidate MigrationRecord) (MigrationRecord, bool) {
	var existing MigrationRecord
	if err := snapshot.DataTo(&existing); err != nil {
		return MigrationRecord{}, false
	}
	if existing.Kind != candidate.Kind || existing.SpaceID != candidate.SpaceID || existing.LegacyID != candidate.LegacyID || existing.TargetPath != candidate.TargetPath || existing.SourceDigest == "" {
		return existing, false
	}
	return existing, migrationDigest(existing) == existing.SourceDigest
}

func snapshotDigest(snapshot *firestore.DocumentSnapshot) string {
	encoded, err := canonicalJSONFromValue(snapshot.Data())
	if err != nil {
		return "unreadable"
	}
	digest := sha256Sum(encoded)
	return digest
}

func canonicalJSONFromValue(value any) ([]byte, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return canonicalJSON(encoded)
}

func sha256Sum(value []byte) string {
	digest := sha256.Sum256(value)
	return fmt.Sprintf("%x", digest)
}
