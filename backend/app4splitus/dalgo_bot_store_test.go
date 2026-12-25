package app4splitus

import (
	"context"
	"errors"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
	"github.com/sneat-co/splitus/backend/models4splitus"
)

const storeSpaceID = "space1"

var (
	storeTime   = time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	storeDigest = opaqueDigest("command")
	otherDigest = opaqueDigest("other command")
)

func newBotStore(db dal.DB) *DalgoBotBillStore {
	return &DalgoBotBillStore{db: db, now: func() time.Time { return storeTime }}
}

// validBotBill is an outstanding bill of 1.00 EUR paid by user-1 and split
// equally with user-2.
func validBotBill(billID string) models4splitus.BotBillReadModel {
	return models4splitus.BotBillReadModel{
		Ref: models4splitus.BillRef{SpaceID: storeSpaceID, BillID: billID}, Revision: 2, Status: models4splitus.BotBillStatusOutstanding, SplitMode: models4splitus.BotSplitModeEqually,
		Title: "Power", Currency: "EUR", TotalMinor: 100, CreatorUserID: "user-1", CreatedAt: storeTime, UpdatedAt: storeTime,
		Members: []models4splitus.BotBillMember{{MemberID: "user-1", UserID: "user-1", PaidMinor: 100}, {MemberID: "user-2", UserID: "user-2"}},
	}
}

func validSettlement() models4splitus.BotSettlementReadModel {
	return models4splitus.BotSettlementReadModel{SettlementID: "settlement-1", SpaceID: storeSpaceID, FromMemberID: "user-2", ToMemberID: "user-1", Currency: "EUR", AmountMinor: 50, BillIDs: []string{"bill-1"}, CreatedAt: storeTime}
}

// seedBotBills stores bills under their own keys, whether or not they are valid.
func seedBotBills(t *testing.T, db dal.DB, bills ...models4splitus.BotBillReadModel) {
	t.Helper()
	for _, bill := range bills {
		putRecords(t, db, record.NewRecordWithData(newBotStore(db).billRef(bill.Ref), &bill))
	}
}

func seededBotDB(t *testing.T) dal.DB {
	t.Helper()
	db := sneatcoretesting.NewInMemoryTestDB()
	seedBotBills(t, db, validBotBill("bill-1"))
	return db
}

func TestNewDalgoBotBillStoreRequiresDatabase(t *testing.T) {
	t.Parallel()
	if store, err := NewDalgoBotBillStore(nil); err == nil || store != nil {
		t.Fatalf("store = %v, err = %v", store, err)
	}
}

func TestBotStoreReportsEveryStorageFailure(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ref := validBotBill("bill-1").Ref
	touch := func(bill *models4splitus.BotBillReadModel) error { bill.Revision++; return nil }
	for name, operation := range map[string]func(*DalgoBotBillStore) error{
		"create": func(s *DalgoBotBillStore) error {
			_, err := s.Create(ctx, "op", storeDigest, validBotBill("bill-2"))
			return err
		},
		"read": func(s *DalgoBotBillStore) error {
			_, err := s.Read(ctx, ref)
			return err
		},
		"update": func(s *DalgoBotBillStore) error {
			_, err := s.Update(ctx, "op", storeDigest, ref, touch)
			return err
		},
		"resolve": func(s *DalgoBotBillStore) error {
			_, err := s.ResolveLegacyBill(ctx, "bill-1")
			return err
		},
		"list outstanding": func(s *DalgoBotBillStore) error {
			_, err := s.ListOutstandingForUser(ctx, storeSpaceID, "user-1")
			return err
		},
		"read group": func(s *DalgoBotBillStore) error {
			_, err := s.ReadGroup(ctx, storeSpaceID)
			return err
		},
		"read user summary": func(s *DalgoBotBillStore) error {
			_, err := s.ReadUserSummary(ctx, storeSpaceID, "user-1")
			return err
		},
		"update space": func(s *DalgoBotBillStore) error {
			_, err := s.UpdateSpace(ctx, "op", storeDigest, storeSpaceID, func(*models4splitus.BotSpaceSummary) error { return nil })
			return err
		},
		"save settlement": func(s *DalgoBotBillStore) error {
			_, err := s.SaveSettlement(ctx, "op", storeDigest, validSettlement())
			return err
		},
		"list settlements": func(s *DalgoBotBillStore) error {
			_, err := s.ListSettlements(ctx, storeSpaceID, "")
			return err
		},
		"search": func(s *DalgoBotBillStore) error {
			_, err := s.SearchInline(ctx, "user-1", storeSpaceID, "", 10)
			return err
		},
		"bind chat": func(s *DalgoBotBillStore) error {
			_, err := s.BindChat(ctx, "op", models4splitus.BotChatBinding{SpaceID: storeSpaceID, ChatID: 42})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			requireStorageFailuresReported(t, seededBotDB, func(db dal.DB) error { return operation(newBotStore(db)) })
		})
	}
}

func TestBotStoreRejectsInvalidArgumentsBeforeStorage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ref := validBotBill("bill-1").Ref
	keep := func(*models4splitus.BotBillReadModel) error { return nil }
	keepSpace := func(*models4splitus.BotSpaceSummary) error { return nil }
	create := func(operationID, digest string, mutate func(*models4splitus.BotBillReadModel)) func(*DalgoBotBillStore) error {
		return func(s *DalgoBotBillStore) error {
			bill := validBotBill("bill-2")
			mutate(&bill)
			_, err := s.Create(ctx, operationID, digest, bill)
			return err
		}
	}
	update := func(operationID, digest string, ref models4splitus.BillRef, f func(*models4splitus.BotBillReadModel) error) func(*DalgoBotBillStore) error {
		return func(s *DalgoBotBillStore) error {
			_, err := s.Update(ctx, operationID, digest, ref, f)
			return err
		}
	}
	updateSpace := func(operationID, digest, spaceID string, f func(*models4splitus.BotSpaceSummary) error) func(*DalgoBotBillStore) error {
		return func(s *DalgoBotBillStore) error {
			_, err := s.UpdateSpace(ctx, operationID, digest, spaceID, f)
			return err
		}
	}
	settle := func(operationID, digest string, mutate func(*models4splitus.BotSettlementReadModel)) func(*DalgoBotBillStore) error {
		return func(s *DalgoBotBillStore) error {
			settlement := validSettlement()
			mutate(&settlement)
			_, err := s.SaveSettlement(ctx, operationID, digest, settlement)
			return err
		}
	}
	bind := func(operationID string, binding models4splitus.BotChatBinding) func(*DalgoBotBillStore) error {
		return func(s *DalgoBotBillStore) error {
			_, err := s.BindChat(ctx, operationID, binding)
			return err
		}
	}
	inSpace := func(call func(*DalgoBotBillStore, string) error) func(*DalgoBotBillStore) error {
		return func(s *DalgoBotBillStore) error { return call(s, "Bad-Space") }
	}
	keepBill := func(*models4splitus.BotBillReadModel) {}
	keepSettlement := func(*models4splitus.BotSettlementReadModel) {}
	for name, tc := range map[string]struct {
		call func(*DalgoBotBillStore) error
		want string
	}{
		"create without operation":     {create("", storeDigest, keepBill), "operationID"},
		"create without digest":        {create("op", "", keepBill), "SHA-256 hex"},
		"create with a bad digest":     {create("op", storeDigest[1:]+"G", keepBill), "lowercase hexadecimal"},
		"create of a malformed Space":  {create("op", storeDigest, func(b *models4splitus.BotBillReadModel) { b.Ref.SpaceID = "Bad-Space" }), "Bad-Space"},
		"create without a revision":    {create("op", storeDigest, func(b *models4splitus.BotBillReadModel) { b.Revision = 0 }), ErrBotBillState.Error()},
		"create with a zero total":     {create("op", storeDigest, func(b *models4splitus.BotBillReadModel) { b.TotalMinor = 0 }), ErrBotBillState.Error()},
		"create updated before made":   {create("op", storeDigest, func(b *models4splitus.BotBillReadModel) { b.UpdatedAt = b.CreatedAt.Add(-1) }), ErrBotBillState.Error()},
		"create with a bad status":     {create("op", storeDigest, func(b *models4splitus.BotBillReadModel) { b.Status = "lost" }), ErrBotBillState.Error()},
		"create with a bad split mode": {create("op", storeDigest, func(b *models4splitus.BotBillReadModel) { b.SplitMode = "lost" }), ErrBotBillState.Error()},
		"create with a bad member":     {create("op", storeDigest, func(b *models4splitus.BotBillReadModel) { b.Members[0].MemberID = "" }), "memberID"},
		"read of a malformed Space": {func(s *DalgoBotBillStore) error {
			_, err := s.Read(ctx, models4splitus.BillRef{SpaceID: "Bad-Space", BillID: "b"})
			return err
		}, "Bad-Space"},
		"update without operation": {update("", storeDigest, ref, keep), "operationID"},
		"update without digest":    {update("op", "", ref, keep), "SHA-256 hex"},
		"update without bill":      {update("op", storeDigest, models4splitus.BillRef{SpaceID: storeSpaceID}, keep), "billID"},
		"update without change":    {update("op", storeDigest, ref, nil), "update is required"},
		"resolve without bill":     {func(s *DalgoBotBillStore) error { _, err := s.ResolveLegacyBill(ctx, ""); return err }, "billID"},
		"list outstanding": {inSpace(func(s *DalgoBotBillStore, id string) error {
			_, err := s.ListOutstandingForUser(ctx, id, "user-1")
			return err
		}), "Bad-Space"},
		"read group":                   {inSpace(func(s *DalgoBotBillStore, id string) error { _, err := s.ReadGroup(ctx, id); return err }), "Bad-Space"},
		"summary without user":         {func(s *DalgoBotBillStore) error { _, err := s.ReadUserSummary(ctx, storeSpaceID, ""); return err }, "userID"},
		"list settlements":             {inSpace(func(s *DalgoBotBillStore, id string) error { _, err := s.ListSettlements(ctx, id, ""); return err }), "Bad-Space"},
		"update space without op":      {updateSpace("", storeDigest, storeSpaceID, keepSpace), "operationID"},
		"update space without digest":  {updateSpace("op", "", storeSpaceID, keepSpace), "SHA-256 hex"},
		"update of a malformed Space":  {updateSpace("op", storeDigest, "Bad-Space", keepSpace), "Bad-Space"},
		"update space without change":  {updateSpace("op", storeDigest, storeSpaceID, nil), "update is required"},
		"settlement without operation": {settle("", storeDigest, keepSettlement), "operationID"},
		"settlement without digest":    {settle("op", "", keepSettlement), "SHA-256 hex"},
		"settlement without ID":        {settle("op", storeDigest, func(s *models4splitus.BotSettlementReadModel) { s.SettlementID = "" }), "settlementID"},
		"settlement in a bad Space":    {settle("op", storeDigest, func(s *models4splitus.BotSettlementReadModel) { s.SpaceID = "Bad-Space" }), "Bad-Space"},
		"settlement with oneself":      {settle("op", storeDigest, func(s *models4splitus.BotSettlementReadModel) { s.ToMemberID = s.FromMemberID }), ErrBotBillState.Error()},
		"settlement without amount":    {settle("op", storeDigest, func(s *models4splitus.BotSettlementReadModel) { s.AmountMinor = 0 }), ErrBotBillState.Error()},
		"bind without operation":       {bind("", models4splitus.BotChatBinding{SpaceID: storeSpaceID, ChatID: 1}), "operationID"},
		"bind without chat":            {bind("op", models4splitus.BotChatBinding{SpaceID: storeSpaceID}), "chat IDs"},
		"bind of a malformed Space":    {bind("op", models4splitus.BotChatBinding{SpaceID: "Bad-Space", ChatID: 1}), "Space and chat IDs"},
	} {
		t.Run(name, func(t *testing.T) {
			db := &faultDB{}
			requireErrorContains(t, tc.call(newBotStore(db)), tc.want)
			if len(db.calls) != 0 {
				t.Fatalf("storage calls = %v", db.calls)
			}
		})
	}
}

func TestBotStoreOperationsReplayOnceAndRejectReuse(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	type outcome = any
	for name, tc := range map[string]struct {
		run        func(s *DalgoBotBillStore, operationID, digest string) (outcome, error)
		reusedByID bool // a second operation on the same record is also a conflict
	}{
		"create": {reusedByID: true, run: func(s *DalgoBotBillStore, operationID, digest string) (outcome, error) {
			return s.Create(ctx, operationID, digest, validBotBill("bill-2"))
		}},
		"update": {run: func(s *DalgoBotBillStore, operationID, digest string) (outcome, error) {
			return s.Update(ctx, operationID, digest, validBotBill("bill-1").Ref, func(bill *models4splitus.BotBillReadModel) error { bill.Revision++; return nil })
		}},
		"space": {run: func(s *DalgoBotBillStore, operationID, digest string) (outcome, error) {
			return s.UpdateSpace(ctx, operationID, digest, storeSpaceID, func(space *models4splitus.BotSpaceSummary) error {
				space.Members = append(space.Members, secondMember)
				return nil
			})
		}},
		"settlement": {reusedByID: true, run: func(s *DalgoBotBillStore, operationID, digest string) (outcome, error) {
			return s.SaveSettlement(ctx, operationID, digest, validSettlement())
		}},
	} {
		t.Run(name, func(t *testing.T) {
			store := newBotStore(seededBotDB(t))
			first, err := tc.run(store, "op", storeDigest)
			if err != nil {
				t.Fatal(err)
			}
			replayed, err := tc.run(store, "op", storeDigest)
			if err != nil || !reflect.DeepEqual(first, replayed) {
				t.Fatalf("first = %+v, replayed = %+v, err = %v", first, replayed, err)
			}
			if _, err = tc.run(store, "op", otherDigest); !errors.Is(err, ErrOperationConflict) {
				t.Fatalf("reused operation ID error = %v", err)
			}
			if _, err = tc.run(store, "op-2", storeDigest); errors.Is(err, ErrOperationConflict) != tc.reusedByID {
				t.Fatalf("second operation error = %v", err)
			}
		})
	}
	store := newBotStore(seededBotDB(t))
	binding := models4splitus.BotChatBinding{SpaceID: storeSpaceID, ChatID: 42, Title: "House"}
	for range 2 {
		if bound, err := store.BindChat(ctx, "op", binding); err != nil || bound != binding {
			t.Fatalf("binding = %+v, err = %v", bound, err)
		}
	}
	changed := binding
	changed.ChatID = 43
	if _, err := store.BindChat(ctx, "op", changed); !errors.Is(err, ErrOperationConflict) {
		t.Fatalf("changed binding error = %v", err)
	}
	if group, err := store.ReadGroup(ctx, storeSpaceID); err != nil || group.Chat != binding {
		t.Fatalf("group = %+v, err = %v", group, err)
	}
}

func TestBotStoreRejectsCorruptStoredState(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	moved := validBotBill("bill-1")
	moved.Ref.BillID = "another"
	ref := validBotBill("bill-1").Ref
	db := sneatcoretesting.NewInMemoryTestDB()
	store := newBotStore(db)
	foreignSettlement := validSettlement()
	foreignSettlement.SpaceID = "space2"
	putRecords(t, db,
		record.NewRecordWithData(store.billRef(ref), &moved),
		record.NewRecordWithData(store.spaceRef(storeSpaceID), &models4splitus.BotSpaceSummary{SpaceID: "space2"}),
		record.NewRecordWithData(store.settlementRef(storeSpaceID, "settlement-1"), &foreignSettlement),
	)
	keep := func(*models4splitus.BotBillReadModel) error { return nil }
	for name, call := range map[string]func() error{
		"read":             func() error { _, err := store.Read(ctx, ref); return err },
		"update":           func() error { _, err := store.Update(ctx, "op", storeDigest, ref, keep); return err },
		"list bills":       func() error { _, err := store.ListBillsForSpace(ctx, storeSpaceID); return err },
		"read group":       func() error { _, err := store.ReadGroup(ctx, storeSpaceID); return err },
		"list settlements": func() error { _, err := store.ListSettlements(ctx, storeSpaceID, ""); return err },
	} {
		if err := call(); !errors.Is(err, ErrBotBillState) {
			t.Errorf("%s error = %v", name, err)
		}
	}
	if _, err := store.Read(ctx, models4splitus.BillRef{SpaceID: storeSpaceID, BillID: "missing"}); !errors.Is(err, ErrBotBillNotFound) {
		t.Errorf("missing bill error = %v", err)
	}
}

func TestBotStoreUpdatesMustKeepTheBillAndSpaceValid(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newBotStore(seededBotDB(t))
	ref := validBotBill("bill-1").Ref
	rejected := errors.New("rejected")
	for name, tc := range map[string]struct {
		update func(*models4splitus.BotBillReadModel) error
		want   error
	}{
		"moved bill":         {func(b *models4splitus.BotBillReadModel) error { b.Ref.BillID = "another"; return nil }, ErrBotBillState},
		"earlier revision":   {func(b *models4splitus.BotBillReadModel) error { b.Revision--; return nil }, ErrBotBillState},
		"invalid total":      {func(b *models4splitus.BotBillReadModel) error { b.TotalMinor = 0; return nil }, ErrBotBillState},
		"refused by command": {func(b *models4splitus.BotBillReadModel) error { b.Title = "x"; return rejected }, rejected},
	} {
		if _, err := store.Update(ctx, "op", storeDigest, ref, tc.update); !errors.Is(err, tc.want) {
			t.Errorf("%s error = %v, want %v", name, err, tc.want)
		}
	}
	if stored, err := store.Read(ctx, ref); err != nil || stored.Revision != 2 || stored.Title != "Power" || stored.TotalMinor != 100 {
		t.Fatalf("stored bill = %+v, err = %v", stored, err)
	}
	if _, err := store.UpdateSpace(ctx, "op", storeDigest, storeSpaceID, func(*models4splitus.BotSpaceSummary) error { return rejected }); !errors.Is(err, rejected) {
		t.Fatalf("space update error = %v", err)
	}
}

func TestResolveLegacyBillRequiresOneMatch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := seededBotDB(t)
	twin := validBotBill("bill-1")
	twin.Ref.SpaceID = "space2"
	seedBotBills(t, db, validBotBill("only-here"), twin)
	store := newBotStore(db)
	if ref, err := store.ResolveLegacyBill(ctx, "only-here"); err != nil || ref != validBotBill("only-here").Ref {
		t.Fatalf("ref = %+v, err = %v", ref, err)
	}
	if _, err := store.ResolveLegacyBill(ctx, "missing"); !errors.Is(err, ErrBotBillNotFound) {
		t.Fatalf("missing bill error = %v", err)
	}
	_, err := store.ResolveLegacyBill(ctx, "bill-1")
	if !errors.Is(err, ErrBotBillState) {
		t.Fatalf("ambiguous bill error = %v", err)
	}
	requireErrorContains(t, err, "ambiguous")
}

func TestBotStoreListsFilterAndSortBills(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	with := func(id, title string, status models4splitus.BotBillStatus) models4splitus.BotBillReadModel {
		bill := validBotBill(id)
		bill.Title, bill.Status = title, status
		return bill
	}
	strangers := with("z", "Water", models4splitus.BotBillStatusOutstanding)
	strangers.Members = strangers.Members[1:]
	db := sneatcoretesting.NewInMemoryTestDB()
	seedBotBills(t, db,
		with("d", "Water", models4splitus.BotBillStatusOutstanding), with("b", "Water", models4splitus.BotBillStatusOutstanding), with("c", "Gas", models4splitus.BotBillStatusOutstanding),
		with("draft", "Rent", models4splitus.BotBillStatusDraft), with("gone", "Water", models4splitus.BotBillStatusDeleted), strangers)
	store := newBotStore(db)
	if _, err := store.UpdateSpace(ctx, "op", storeDigest, storeSpaceID, func(space *models4splitus.BotSpaceSummary) error {
		space.Title, space.Outstanding = "Home", []models4splitus.BotBillSummary{{Title: "stale"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	check := func(name string, bills []models4splitus.BotBillSummary, err error, want ...string) {
		t.Helper()
		ids := make([]string, len(bills))
		for i, bill := range bills {
			ids[i] = bill.Ref.BillID
		}
		if err != nil || !reflect.DeepEqual(ids, want) {
			t.Errorf("%s = %v, err = %v, want %v", name, ids, err, want)
		}
	}
	bills, err := store.ListOutstandingForUser(ctx, storeSpaceID, "user-1")
	check("outstanding for user-1", bills, err, "c", "b", "d")
	bills, err = store.ListBillsForSpace(ctx, storeSpaceID)
	check("bills of the Space", bills, err, "c", "draft", "b", "d", "z")
	group, err := store.ReadGroup(ctx, storeSpaceID)
	check("group outstanding", group.Space.Outstanding, err, "c", "b", "d", "z")
	if group.Space.Title != "Home" {
		t.Errorf("group = %+v", group)
	}
	bills, err = store.SearchInline(ctx, "user-1", storeSpaceID, "  WATER ", 10)
	check("search for water", bills, err, "b", "d")
	bills, err = store.SearchInline(ctx, "user-1", storeSpaceID, "", 2)
	check("limited search", bills, err, "c", "draft")
}

func TestListSettlementsReturnsNewestFirst(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newBotStore(sneatcoretesting.NewInMemoryTestDB())
	for id, createdAt := range map[string]time.Time{"b": storeTime, "a": storeTime, "newest": storeTime.Add(time.Hour)} {
		settlement := validSettlement()
		settlement.SettlementID, settlement.CreatedAt = id, createdAt
		if _, err := store.SaveSettlement(ctx, "op-"+id, storeDigest, settlement); err != nil {
			t.Fatal(err)
		}
	}
	settlements, err := store.ListSettlements(ctx, storeSpaceID, "user-1")
	if err != nil || len(settlements) != 3 || settlements[0].SettlementID != "newest" || settlements[1].SettlementID != "a" || settlements[2].SettlementID != "b" {
		t.Fatalf("settlements = %+v, err = %v", settlements, err)
	}
	if settlements[0].AmountMinor != 50 || !reflect.DeepEqual(settlements[0].BillIDs, []string{"bill-1"}) {
		t.Fatalf("settlement = %+v", settlements[0])
	}
}

func TestUserSummaryBalancesMatchWhatPostingAllocates(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	equal := validBotBill("equal") // 1.01 paid by user-1: owes 0.51 and 0.50
	equal.TotalMinor, equal.Members[0].PaidMinor = 101, 101
	exact := validBotBill("exact") // 1.00 paid by user-1: owes 0.30 and 0.70
	exact.SplitMode, exact.Members[0].OwesMinor, exact.Members[1].OwesMinor = models4splitus.BotSplitModeExactAmount, 30, 70
	dollars := validBotBill("dollars")
	dollars.Currency, dollars.SplitMode, dollars.Members[0].Shares, dollars.Members[1].Shares = "USD", models4splitus.BotSplitModeShares, 1, 3
	unbalanced := validBotBill("unbalanced") // cannot be allocated: keeps the recorded amounts
	unbalanced.Currency, unbalanced.SplitMode, unbalanced.Members[1].OwesMinor = "GBP", models4splitus.BotSplitModeExactAmount, 40
	draft := validBotBill("draft")
	draft.Status = models4splitus.BotBillStatusDraft
	db := sneatcoretesting.NewInMemoryTestDB()
	seedBotBills(t, db, equal, exact, dollars, unbalanced, draft)
	store := newBotStore(db)
	for userID, want := range map[string]map[string]int64{
		"user-1":  {"EUR": 50 + 70, "USD": 75, "GBP": 100},
		"user-2":  {"EUR": -50 - 70, "USD": -75, "GBP": -40},
		"unknown": {},
	} {
		summary, err := store.ReadUserSummary(ctx, storeSpaceID, userID)
		if err != nil || summary.UserID != userID || !reflect.DeepEqual(summary.Balances, want) || len(want) > 0 && len(summary.Outstanding) != 4 {
			t.Errorf("summary of %s = %+v, err = %v, want balances %v", userID, summary, err, want)
		}
	}
}

func TestUserSummaryReportsOverflowInsteadOfAWrongBalance(t *testing.T) {
	t.Parallel()
	huge, cent := validBotBill("a"), validBotBill("b")
	huge.SplitMode, huge.Members[0].PaidMinor = models4splitus.BotSplitModeExactAmount, math.MaxInt64
	cent.SplitMode, cent.Members[0].PaidMinor = models4splitus.BotSplitModeExactAmount, 1
	db := sneatcoretesting.NewInMemoryTestDB()
	seedBotBills(t, db, huge, cent)
	_, err := newBotStore(db).ReadUserSummary(context.Background(), storeSpaceID, "user-1")
	requireErrorContains(t, err, "overflows")
}
