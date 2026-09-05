package app4splitus

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/debtus/contract4debtus"
)

type testLegacyReader struct{ records []LegacyRecord }

func (r testLegacyReader) ReadLegacyBatch(_ context.Context, cursor string, limit int) (LegacyBatch, error) {
	start := 0
	if cursor != "" {
		var err error
		start, err = strconv.Atoi(cursor)
		if err != nil {
			return LegacyBatch{}, err
		}
	}
	if start >= len(r.records) {
		return LegacyBatch{}, nil
	}
	end := start + limit
	if end > len(r.records) {
		end = len(r.records)
	}
	next := ""
	if end < len(r.records) {
		next = strconv.Itoa(end)
	}
	return LegacyBatch{Records: append([]LegacyRecord(nil), r.records[start:end]...), NextCursor: next}, nil
}

type testMigrationStore struct{ records map[string]MigrationRecord }

func (s *testMigrationStore) Inspect(_ context.Context, record MigrationRecord) (ReconciliationState, string, error) {
	existing, ok := s.records[record.TargetPath]
	if !ok {
		return ReconciliationMissing, "", nil
	}
	if existing.SourceDigest == record.SourceDigest {
		return ReconciliationIdentical, existing.SourceDigest, nil
	}
	return ReconciliationDiverged, existing.SourceDigest, nil
}

func (s *testMigrationStore) Apply(_ context.Context, record MigrationRecord) (MigrationDisposition, string, error) {
	existing, ok := s.records[record.TargetPath]
	if !ok {
		s.records[record.TargetPath] = record
		return MigrationCreated, "", nil
	}
	if existing.SourceDigest == record.SourceDigest {
		return MigrationUnchanged, existing.SourceDigest, nil
	}
	s.records[record.TargetPath] = record
	return MigrationUpdated, existing.SourceDigest, nil
}

type testReporter struct{ reports []MigrationReport }

func (r *testReporter) WriteReconciliationReport(_ context.Context, report MigrationReport) error {
	r.reports = append(r.reports, report)
	return nil
}

func TestMigrationIsIdempotentAndPreservesLegacyIdentity(t *testing.T) {
	ctx := context.Background()
	reader := testLegacyReader{records: []LegacyRecord{
		{Kind: LegacyBillEntry, SpaceID: "space-1", LegacyID: "bill-7", LegacyCollection: "BillEntry", Status: "outstanding", BillIDs: []string{"debtus-11"}, ReturnChain: []string{"return-3", "return-4"}, DebtusSourceRefs: []contract4debtus.SourceRef{{Namespace: contract4debtus.SourceNamespaceSplitus, SpaceID: "space-1", RecordID: "bill-7"}}, Payload: []byte(`{"z":2,"a":1}`)},
		{Kind: LegacyBillHistory, SpaceID: "space-1", LegacyID: "history-8", LegacyCollection: "bill_history", BillIDs: []string{"bill-7"}, Payload: []byte(`{"action":"created"}`)},
		{Kind: LegacyBillSchedule, SpaceID: "space-1", LegacyID: "schedule-9", LegacyCollection: "BillSchedule", BillIDs: []string{"bill-7"}, Payload: []byte(`{"period":"monthly"}`)},
		{Kind: LegacySpaceSummary, SpaceID: "space-1", LegacyID: "space-1", LegacyCollection: "splitus-space", BillIDs: []string{"bill-7"}, Payload: []byte(`{"currency":"EUR"}`)},
		{Kind: LegacyUserSummary, SpaceID: "space-1", LegacyID: "user-1", LegacyCollection: "splitus-user", BillIDs: []string{"bill-7"}, Payload: []byte(`{"balance":4500}`)},
	}}
	store := &testMigrationStore{records: map[string]MigrationRecord{}}
	reporter := &testReporter{}
	gateStore := &testCutoverStore{state: CutoverState{Mode: CutoverModePaused, Revision: 1}}
	gate, err := NewCoordinatedWriterGate(gateStore)
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewMigrationService(reader, store, reporter, gate)
	if err != nil {
		t.Fatal(err)
	}
	fixedTime := time.Date(2026, 9, 5, 19, 0, 0, 0, time.UTC)
	service.now = func() time.Time { return fixedTime }

	first, err := service.Run(ctx, MigrationOptions{BatchSize: 1})
	if err != nil {
		t.Fatal(err)
	}
	if first.Created != 5 || first.Unchanged != 0 || first.Conflicts != 0 {
		t.Fatalf("first report = %+v", first)
	}
	second, err := service.Run(ctx, MigrationOptions{BatchSize: 2})
	if err != nil {
		t.Fatal(err)
	}
	if second.Created != 0 || second.Unchanged != 5 || second.Updated != 0 || !second.Reconciled() {
		t.Fatalf("second report = %+v", second)
	}
	bill := store.records["/spaces/space-1/ext/splitus/legacyBillEntries/bill-7"]
	if bill.Status != "outstanding" || len(bill.BillIDs) != 1 || bill.BillIDs[0] != "debtus-11" || len(bill.ReturnChain) != 2 || bill.DebtusSourceRefs[0].RecordID != "bill-7" {
		t.Fatalf("legacy identity was not preserved: %+v", bill)
	}
	if string(bill.Payload) != `{"a":1,"z":2}` {
		t.Fatalf("canonical payload = %s", bill.Payload)
	}
	for _, path := range []string{
		"/spaces/space-1/ext/splitus/legacyBillHistory/history-8",
		"/spaces/space-1/ext/splitus/legacyBillSchedules/schedule-9",
		"/spaces/space-1/ext/splitus/legacySpaceSummaries/space-1",
		"/spaces/space-1/ext/splitus/legacyUserSummaries/user-1",
	} {
		if _, ok := store.records[path]; !ok {
			t.Fatalf("missing space-bounded migration record %q", path)
		}
	}
	reader.records[0].Payload = []byte(`{"a":1,"z":3}`)
	service.reader = reader
	dryRun, err := service.Run(ctx, MigrationOptions{BatchSize: 5, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if dryRun.Diverged != 1 || dryRun.Unchanged != 4 || len(dryRun.Issues) != 1 || dryRun.Issues[0].ActualDigest == "" {
		t.Fatalf("divergence report = %+v", dryRun)
	}
	updated, err := service.Run(ctx, MigrationOptions{BatchSize: 5})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Updated != 1 || updated.Unchanged != 4 || !updated.Reconciled() {
		t.Fatalf("update report = %+v", updated)
	}
	if len(reporter.reports) != 4 {
		t.Fatalf("reports = %d, want 4", len(reporter.reports))
	}
}

func TestMigrationDryRunReportsMissingWithoutWriting(t *testing.T) {
	ctx := context.Background()
	reader := testLegacyReader{records: []LegacyRecord{{Kind: LegacyBillSchedule, SpaceID: "space-2", LegacyID: "schedule-1", LegacyCollection: "BillSchedule", Payload: []byte(`{"period":"monthly"}`)}}}
	store := &testMigrationStore{records: map[string]MigrationRecord{}}
	reporter := &testReporter{}
	gateStore := &testCutoverStore{state: CutoverState{Mode: CutoverModeLegacy, Revision: 1}}
	gate, err := NewCoordinatedWriterGate(gateStore)
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewMigrationService(reader, store, reporter, gate)
	if err != nil {
		t.Fatal(err)
	}
	report, err := service.Run(ctx, MigrationOptions{BatchSize: 10, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if report.Missing != 1 || report.Created != 0 || report.Reconciled() {
		t.Fatalf("dry-run report = %+v", report)
	}
	if len(store.records) != 0 {
		t.Fatalf("dry run wrote %d records", len(store.records))
	}
}
