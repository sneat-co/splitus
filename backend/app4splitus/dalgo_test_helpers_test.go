package app4splitus

import (
	"context"
	"reflect"
	"testing"

	"github.com/dal-go/dalgo/adapters/dalgo2memory"
	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/dal-go/record/update"
)

func newTestDALgoDB(t *testing.T) (context.Context, dal.DB) {
	t.Helper()
	return context.Background(), dalgo2memory.New(dalgo2memory.FirestoreProfile())
}

func deleteDALgoKeys(t *testing.T, db dal.DB, keys ...*record.Key) {
	t.Helper()
	for _, key := range keys {
		err := db.RunReadwriteTransaction(context.Background(), func(ctx context.Context, tx dal.ReadwriteTransaction) error {
			return tx.Delete(ctx, key)
		})
		if err != nil && !record.IsNotFound(err) {
			t.Errorf("cleanup %s: %v", key, err)
		}
	}
}

func updateDALgo(ctx context.Context, db dal.DB, key *record.Key, updates ...update.Update) error {
	return db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Update(ctx, key, updates)
	})
}

func deleteDALgoCollection(t *testing.T, db dal.DB, collection dal.CollectionRef) {
	t.Helper()
	records := listDALgoCollection(t, db, collection)
	for _, rec := range records {
		deleteDALgoKeys(t, db, rec.Key())
	}
}

func listDALgoCollection(t *testing.T, db dal.DB, collection dal.CollectionRef) []record.Record {
	t.Helper()
	query := dal.From(collection).NewQuery().SelectIntoRecord(func() record.Record {
		return record.NewRecordWithIncompleteKey(collection.Name(), reflect.String, new(map[string]any))
	})
	records, err := dal.ExecuteQueryAndReadAllToRecords(context.Background(), query, db)
	if err != nil {
		t.Errorf("list cleanup collection %s: %v", collection, err)
		return nil
	}
	return records
}
