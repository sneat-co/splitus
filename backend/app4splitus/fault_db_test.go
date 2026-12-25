package app4splitus

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
)

var errInjected = errors.New("injected storage failure")

// faultDB fails its failAt-th storage operation (1-based). Operations are
// counted across direct calls and transactions; zero never fails.
type faultDB struct {
	dal.DB
	failAt int
	calls  []string
	// replayTx runs every transaction body twice, the first time rolled back,
	// as a contended transaction does.
	replayTx bool
}

func (f *faultDB) fail(operation string) error {
	f.calls = append(f.calls, operation)
	if len(f.calls) == f.failAt {
		return errInjected
	}
	return nil
}

func (f *faultDB) Get(ctx context.Context, r record.Record) error {
	if err := f.fail("Get " + r.Key().String()); err != nil {
		return err
	}
	return f.DB.Get(ctx, r)
}

func (f *faultDB) GetMulti(ctx context.Context, records []record.Record) error {
	if err := f.fail("GetMulti"); err != nil {
		return err
	}
	return f.DB.GetMulti(ctx, records)
}

func (f *faultDB) ExecuteQueryToRecordsReader(ctx context.Context, query dal.Query) (dal.RecordsReader, error) {
	if err := f.fail("Query"); err != nil {
		return nil, err
	}
	return f.DB.ExecuteQueryToRecordsReader(ctx, query)
}

func (f *faultDB) RunReadwriteTransaction(ctx context.Context, worker dal.RWTxWorker, options ...dal.TransactionOption) error {
	if f.replayTx {
		if err := f.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
			_ = worker(ctx, tx)
			return errInjected
		}, options...); !errors.Is(err, errInjected) {
			return err
		}
	}
	return f.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return worker(ctx, faultTx{ReadwriteTransaction: tx, db: f})
	}, options...)
}

type faultTx struct {
	dal.ReadwriteTransaction
	db *faultDB
}

func (t faultTx) Get(ctx context.Context, r record.Record) error {
	if err := t.db.fail("tx.Get " + r.Key().String()); err != nil {
		return err
	}
	return t.ReadwriteTransaction.Get(ctx, r)
}

func (t faultTx) GetMulti(ctx context.Context, records []record.Record) error {
	if err := t.db.fail("tx.GetMulti"); err != nil {
		return err
	}
	return t.ReadwriteTransaction.GetMulti(ctx, records)
}

func (t faultTx) Exists(ctx context.Context, key *record.Key) (bool, error) {
	if err := t.db.fail("tx.Exists " + key.String()); err != nil {
		return false, err
	}
	return t.ReadwriteTransaction.Exists(ctx, key)
}

func (t faultTx) ExecuteQueryToRecordsReader(ctx context.Context, query dal.Query) (dal.RecordsReader, error) {
	if err := t.db.fail("tx.Query"); err != nil {
		return nil, err
	}
	return t.ReadwriteTransaction.ExecuteQueryToRecordsReader(ctx, query)
}

func (t faultTx) Set(ctx context.Context, r record.Record) error {
	if err := t.db.fail("tx.Set " + r.Key().String()); err != nil {
		return err
	}
	return t.ReadwriteTransaction.Set(ctx, r)
}

func (t faultTx) SetMulti(ctx context.Context, records []record.Record) error {
	if err := t.db.fail("tx.SetMulti"); err != nil {
		return err
	}
	return t.ReadwriteTransaction.SetMulti(ctx, records)
}

func (t faultTx) Insert(ctx context.Context, r record.Record, options ...dal.InsertOption) error {
	if err := t.db.fail("tx.Insert " + r.Key().String()); err != nil {
		return err
	}
	return t.ReadwriteTransaction.Insert(ctx, r, options...)
}

func (t faultTx) InsertMulti(ctx context.Context, records []record.Record, options ...dal.InsertOption) error {
	if err := t.db.fail("tx.InsertMulti"); err != nil {
		return err
	}
	return t.ReadwriteTransaction.InsertMulti(ctx, records, options...)
}

// requireStorageFailuresReported runs an operation once per storage call it
// makes, failing that call each time, and requires the operation to report the
// failure every time. Finally it requires the operation to succeed without one.
// seed prepares a fresh database; masks lists errors that may hide the cause.
func requireStorageFailuresReported(t *testing.T, seed func(*testing.T) dal.DB, operation func(dal.DB) error, masks ...error) {
	t.Helper()
	for failAt := 1; ; failAt++ {
		db := &faultDB{DB: seed(t), failAt: failAt}
		err := operation(db)
		if len(db.calls) < failAt {
			if err != nil {
				t.Fatalf("operation without a storage failure: %v", err)
			}
			if failAt == 1 {
				t.Fatal("operation made no storage calls")
			}
			return
		}
		if err == nil {
			t.Fatalf("operation succeeded although %q failed", db.calls[failAt-1])
		}
		reported := errors.Is(err, errInjected) || strings.Contains(err.Error(), errInjected.Error())
		for _, mask := range masks {
			reported = reported || errors.Is(err, mask)
		}
		if !reported {
			t.Fatalf("failure of %q reported as %v", db.calls[failAt-1], err)
		}
	}
}

// putRecords stores fixtures or overwrites stored state, valid or not.
func putRecords(t *testing.T, db dal.DB, records ...record.Record) {
	t.Helper()
	if err := db.RunReadwriteTransaction(context.Background(), func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.SetMulti(ctx, records)
	}); err != nil {
		t.Fatal(err)
	}
}

func requireErrorContains(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %v, want it to contain %q", err, want)
	}
}
