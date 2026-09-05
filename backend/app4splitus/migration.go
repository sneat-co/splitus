package app4splitus

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/debtus/contract4debtus"
)

type LegacyRecordKind string

const (
	LegacyBillEntry    LegacyRecordKind = "BillEntry"
	LegacyBillHistory  LegacyRecordKind = "bill_history"
	LegacyBillSchedule LegacyRecordKind = "BillSchedule"
	LegacySpaceSummary LegacyRecordKind = "SpaceSummary"
	LegacyUserSummary  LegacyRecordKind = "UserSummary"
)

type LegacyRecord struct {
	Kind             LegacyRecordKind
	SpaceID          string
	LegacyID         string
	LegacyCollection string
	Status           string
	BillIDs          []string
	ReturnChain      []string
	DebtusSourceRefs []contract4debtus.SourceRef
	Payload          json.RawMessage
}

type LegacyBatch struct {
	Records    []LegacyRecord
	NextCursor string
}

type LegacyReader interface {
	ReadLegacyBatch(context.Context, string, int) (LegacyBatch, error)
}

type MigrationRecord struct {
	Kind             LegacyRecordKind            `json:"kind" firestore:"kind"`
	SpaceID          string                      `json:"spaceID" firestore:"spaceID"`
	LegacyID         string                      `json:"legacyID" firestore:"legacyID"`
	LegacyCollection string                      `json:"legacyCollection" firestore:"legacyCollection"`
	TargetPath       string                      `json:"targetPath" firestore:"targetPath"`
	SourceDigest     string                      `json:"sourceDigest" firestore:"sourceDigest"`
	Status           string                      `json:"status,omitempty" firestore:"status,omitempty"`
	BillIDs          []string                    `json:"billIDs,omitempty" firestore:"billIDs,omitempty"`
	ReturnChain      []string                    `json:"returnChain,omitempty" firestore:"returnChain,omitempty"`
	DebtusSourceRefs []contract4debtus.SourceRef `json:"debtusSourceRefs,omitempty" firestore:"debtusSourceRefs,omitempty"`
	Payload          json.RawMessage             `json:"payload" firestore:"payload"`
	MigratedAt       time.Time                   `json:"migratedAt" firestore:"migratedAt"`
}

type ReconciliationState string

const (
	ReconciliationMissing   ReconciliationState = "missing"
	ReconciliationIdentical ReconciliationState = "identical"
	ReconciliationDiverged  ReconciliationState = "diverged"
)

type MigrationDisposition string

const (
	MigrationCreated   MigrationDisposition = "created"
	MigrationUnchanged MigrationDisposition = "unchanged"
	MigrationUpdated   MigrationDisposition = "updated"
	MigrationConflict  MigrationDisposition = "conflict"
)

// MigrationStore compares and applies one legacy source record atomically.
// Apply must be idempotent by target path plus source digest. It may update a
// previously migrated record only when it can prove that no native Splitus
// write has superseded the stored legacy source digest.
type MigrationStore interface {
	Inspect(context.Context, MigrationRecord) (ReconciliationState, string, error)
	Apply(context.Context, MigrationRecord) (MigrationDisposition, string, error)
}

type ReconciliationIssue struct {
	Kind           LegacyRecordKind    `json:"kind"`
	SpaceID        string              `json:"spaceID"`
	LegacyID       string              `json:"legacyID"`
	TargetPath     string              `json:"targetPath"`
	State          ReconciliationState `json:"state"`
	ExpectedDigest string              `json:"expectedDigest"`
	ActualDigest   string              `json:"actualDigest,omitempty"`
	Detail         string              `json:"detail,omitempty"`
}

type MigrationReport struct {
	DryRun    bool                  `json:"dryRun"`
	StartedAt time.Time             `json:"startedAt"`
	EndedAt   time.Time             `json:"endedAt"`
	Scanned   int                   `json:"scanned"`
	Created   int                   `json:"created"`
	Updated   int                   `json:"updated"`
	Unchanged int                   `json:"unchanged"`
	Conflicts int                   `json:"conflicts"`
	Missing   int                   `json:"missing"`
	Diverged  int                   `json:"diverged"`
	Issues    []ReconciliationIssue `json:"issues,omitempty"`
}

func (r MigrationReport) Reconciled() bool {
	return r.Conflicts == 0 && r.Diverged == 0 && (!r.DryRun || r.Missing == 0)
}

type ReconciliationReporter interface {
	WriteReconciliationReport(context.Context, MigrationReport) error
}

type MigrationOptions struct {
	DryRun     bool
	BatchSize  int
	MaxRecords int
}

type MigrationService struct {
	reader   LegacyReader
	store    MigrationStore
	reporter ReconciliationReporter
	gate     WriterGate
	now      func() time.Time
}

func NewMigrationService(reader LegacyReader, store MigrationStore, reporter ReconciliationReporter, gate WriterGate) (*MigrationService, error) {
	if reader == nil || store == nil || reporter == nil || gate == nil {
		return nil, errors.New("legacy reader, migration store, reconciliation reporter, and writer gate are required")
	}
	return &MigrationService{reader: reader, store: store, reporter: reporter, gate: gate, now: time.Now}, nil
}

func (s *MigrationService) Run(ctx context.Context, options MigrationOptions) (MigrationReport, error) {
	if options.BatchSize <= 0 || options.BatchSize > 1000 {
		return MigrationReport{}, errors.New("migration batch size must be between 1 and 1000")
	}
	if options.MaxRecords < 0 {
		return MigrationReport{}, errors.New("migration max records must not be negative")
	}
	report := MigrationReport{DryRun: options.DryRun, StartedAt: s.now().UTC()}
	var lease WriterLease
	var err error
	if !options.DryRun {
		lease, err = s.gate.Enter(ctx, WriterMigration, "migration.apply")
		if err != nil {
			return report, err
		}
		defer releaseLease(ctx, lease)
	}
	cursor := ""
	seenCursors := map[string]bool{}
	for {
		if seenCursors[cursor] {
			return s.finishMigration(ctx, report, errors.New("legacy migration cursor repeated"))
		}
		seenCursors[cursor] = true
		batch, readErr := s.reader.ReadLegacyBatch(ctx, cursor, options.BatchSize)
		if readErr != nil {
			return s.finishMigration(ctx, report, readErr)
		}
		for _, legacy := range batch.Records {
			if options.MaxRecords > 0 && report.Scanned >= options.MaxRecords {
				return s.finishMigration(ctx, report, nil)
			}
			record, recordErr := s.buildMigrationRecord(legacy)
			report.Scanned++
			if recordErr != nil {
				report.Conflicts++
				report.Issues = append(report.Issues, ReconciliationIssue{Kind: legacy.Kind, SpaceID: legacy.SpaceID, LegacyID: legacy.LegacyID, State: ReconciliationDiverged, Detail: recordErr.Error()})
				continue
			}
			if options.DryRun {
				state, actual, inspectErr := s.store.Inspect(ctx, record)
				if inspectErr != nil {
					return s.finishMigration(ctx, report, inspectErr)
				}
				s.recordInspection(&report, record, state, actual)
				continue
			}
			disposition, actual, applyErr := s.store.Apply(ctx, record)
			if applyErr != nil {
				return s.finishMigration(ctx, report, applyErr)
			}
			s.recordDisposition(&report, record, disposition, actual)
		}
		if batch.NextCursor == "" {
			return s.finishMigration(ctx, report, nil)
		}
		cursor = batch.NextCursor
	}
}

func (s *MigrationService) finishMigration(ctx context.Context, report MigrationReport, runErr error) (MigrationReport, error) {
	report.EndedAt = s.now().UTC()
	if err := s.reporter.WriteReconciliationReport(ctx, report); err != nil {
		if runErr != nil {
			return report, errors.Join(runErr, err)
		}
		return report, err
	}
	return report, runErr
}

func (s *MigrationService) buildMigrationRecord(legacy LegacyRecord) (MigrationRecord, error) {
	if err := validateStorageID("spaceID", legacy.SpaceID); err != nil {
		return MigrationRecord{}, err
	}
	if err := validateStorageID("legacyID", legacy.LegacyID); err != nil {
		return MigrationRecord{}, err
	}
	if legacy.LegacyCollection == "" {
		return MigrationRecord{}, errors.New("legacy collection is required")
	}
	payload, err := canonicalJSON(legacy.Payload)
	if err != nil {
		return MigrationRecord{}, fmt.Errorf("legacy payload: %w", err)
	}
	targetPath, err := SplitusTargetPath(legacy.SpaceID, legacy.Kind, legacy.LegacyID)
	if err != nil {
		return MigrationRecord{}, err
	}
	record := MigrationRecord{
		Kind: legacy.Kind, SpaceID: legacy.SpaceID, LegacyID: legacy.LegacyID, LegacyCollection: legacy.LegacyCollection,
		TargetPath: targetPath, Status: legacy.Status, BillIDs: append([]string(nil), legacy.BillIDs...),
		ReturnChain: append([]string(nil), legacy.ReturnChain...), DebtusSourceRefs: append([]contract4debtus.SourceRef(nil), legacy.DebtusSourceRefs...),
		Payload: payload, MigratedAt: s.now().UTC(),
	}
	record.SourceDigest = migrationDigest(record)
	return record, nil
}

func (s *MigrationService) recordInspection(report *MigrationReport, record MigrationRecord, state ReconciliationState, actual string) {
	switch state {
	case ReconciliationIdentical:
		report.Unchanged++
	case ReconciliationMissing:
		report.Missing++
	case ReconciliationDiverged:
		report.Diverged++
	default:
		report.Conflicts++
	}
	if state != ReconciliationIdentical {
		report.Issues = append(report.Issues, ReconciliationIssue{Kind: record.Kind, SpaceID: record.SpaceID, LegacyID: record.LegacyID, TargetPath: record.TargetPath, State: state, ExpectedDigest: record.SourceDigest, ActualDigest: actual})
	}
}

func (s *MigrationService) recordDisposition(report *MigrationReport, record MigrationRecord, disposition MigrationDisposition, actual string) {
	switch disposition {
	case MigrationCreated:
		report.Created++
	case MigrationUpdated:
		report.Updated++
	case MigrationUnchanged:
		report.Unchanged++
	case MigrationConflict:
		report.Conflicts++
		report.Issues = append(report.Issues, ReconciliationIssue{Kind: record.Kind, SpaceID: record.SpaceID, LegacyID: record.LegacyID, TargetPath: record.TargetPath, State: ReconciliationDiverged, ExpectedDigest: record.SourceDigest, ActualDigest: actual, Detail: "target contains a native or conflicting write"})
	default:
		report.Conflicts++
		report.Issues = append(report.Issues, ReconciliationIssue{Kind: record.Kind, SpaceID: record.SpaceID, LegacyID: record.LegacyID, TargetPath: record.TargetPath, State: ReconciliationDiverged, ExpectedDigest: record.SourceDigest, ActualDigest: actual, Detail: "migration store returned an unknown disposition"})
	}
}

func SplitusRootPath(spaceID string) (string, error) {
	if err := validateStorageID("spaceID", spaceID); err != nil {
		return "", err
	}
	return "/spaces/" + spaceID + "/ext/splitus", nil
}

func SplitusTargetPath(spaceID string, kind LegacyRecordKind, legacyID string) (string, error) {
	root, err := SplitusRootPath(spaceID)
	if err != nil {
		return "", err
	}
	if err = validateStorageID("legacyID", legacyID); err != nil {
		return "", err
	}
	var collection string
	// MigrationRecord.Payload is the canonicalized legacy source envelope, not
	// a models4splitus.Bill projection. Keep it in explicitly named archive
	// collections so a rehearsal can never masquerade as a native web bill or
	// become a second financial ledger.
	switch kind {
	case LegacyBillEntry:
		collection = "legacyBillEntries"
	case LegacyBillHistory:
		collection = "legacyBillHistory"
	case LegacyBillSchedule:
		collection = "legacyBillSchedules"
	case LegacySpaceSummary:
		collection = "legacySpaceSummaries"
	case LegacyUserSummary:
		collection = "legacyUserSummaries"
	default:
		return "", fmt.Errorf("unsupported legacy Splitus record kind %q", kind)
	}
	return root + "/" + collection + "/" + legacyID, nil
}

func canonicalJSON(payload json.RawMessage) (json.RawMessage, error) {
	if len(payload) == 0 {
		return nil, errors.New("payload is required")
	}
	var value any
	decoder := json.NewDecoder(strings.NewReader(string(payload)))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			err = errors.New("multiple JSON values")
		}
		return nil, err
	}
	canonical, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return canonical, nil
}

func migrationDigest(record MigrationRecord) string {
	value := struct {
		Kind             LegacyRecordKind
		SpaceID          string
		LegacyID         string
		LegacyCollection string
		Status           string
		BillIDs          []string
		ReturnChain      []string
		DebtusSourceRefs []contract4debtus.SourceRef
		Payload          json.RawMessage
	}{record.Kind, record.SpaceID, record.LegacyID, record.LegacyCollection, record.Status, record.BillIDs, record.ReturnChain, record.DebtusSourceRefs, record.Payload}
	encoded, _ := json.Marshal(value)
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
}
