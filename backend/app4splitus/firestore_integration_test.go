package app4splitus

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"cloud.google.com/go/firestore"
	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/dalgo2firestore"
	"github.com/dal-go/record"
	"github.com/sneat-co/sneat-ext-contracts/debtus/contract4debtus"
	"github.com/sneat-co/splitus/backend/dal4splitus"
	"github.com/sneat-co/splitus/backend/models4splitus"
)

func TestFirestoreSaveRetryLostReplyAndRestart(t *testing.T) {
	host := os.Getenv("FIRESTORE_EMULATOR_HOST")
	if host == "" {
		t.Skip("set FIRESTORE_EMULATOR_HOST to a local emulator")
	}
	if !strings.HasPrefix(host, "127.0.0.1:") && !strings.HasPrefix(host, "localhost:") {
		t.Fatal("refusing non-local Firestore emulator")
	}
	ctx := context.Background()
	project := "demo-local-sneat-app"
	client, err := firestore.NewClient(ctx, project)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Errorf("close Firestore client: %v", err)
		}
	})
	db := dalgo2firestore.NewDatabase("(default)", client)
	spaceID := fmt.Sprintf("splitusit%d", time.Now().UnixNano())
	cmd := SaveBillCommand{SpaceID: spaceID, BillID: "bill-real-1", Title: "Electricity", Currency: "EUR", TotalMinor: 900, RecorderUserID: "recorder-user", Revision: 1, Participants: []models4splitus.ParticipantAllocation{{ContactID: "payer-contact", PaidMinor: 900, OwesMinor: 300}, {ContactID: "flatmate-a", OwesMinor: 300}, {ContactID: "flatmate-b", OwesMinor: 300}}}
	_, expectedRequest, err := buildRevision(cmd)
	if err != nil {
		t.Fatal(err)
	}
	// Register cleanup before the first write so a failed save or later assertion
	// cannot leave any successfully created part of the atomic fixture behind.
	t.Cleanup(func() {
		for _, ref := range []*firestore.DocumentRef{client.Doc("spaces/" + spaceID + "/ext/splitus/" + models4splitus.BillsCollection + "/" + cmd.BillID), client.Doc("spaces/" + spaceID + "/ext/splitus/" + models4splitus.AllocationRevisionsCollection + "/" + dal4splitus.AllocationRevisionKey(spaceID, cmd.BillID, 1).ID.(string)), client.Doc("spaces/" + spaceID + "/ext/splitus/" + models4splitus.PostingIntentsCollection + "/" + dal4splitus.PostingIntentKey(spaceID, expectedRequest.OperationKey).ID.(string))} {
			if _, err := ref.Delete(context.Background()); err != nil {
				t.Errorf("cleanup %s: %v", ref.Path, err)
			}
		}
	})
	provider := &lostReplyProvider{}
	service, err := NewService(db, exactAuthorizer{spaceID: spaceID, userID: cmd.RecorderUserID}, provider)
	if err != nil {
		t.Fatal(err)
	}
	intent, err := service.SaveBill(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := service.SaveBill(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	if replayed.InputDigest != intent.InputDigest {
		t.Fatal("save replay changed digest")
	}
	changed := cmd
	changed.Title = "Changed after the same bill identity"
	if _, err := service.SaveBill(ctx, changed); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed replay: got %v, want conflict", err)
	}
	if _, err := service.PostBill(ctx, spaceID, intent.OperationKey, "impersonated-user", Authorization{}); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("impersonated worker: got %v, want unauthorized", err)
	}
	if provider.callCount() != 0 {
		t.Fatal("unauthorized worker reached Debtus provider")
	}
	var bill models4splitus.Bill
	if err := db.Get(ctx, record.NewRecordWithData(dal4splitus.BillKey(spaceID, cmd.BillID), &bill)); err != nil {
		t.Fatalf("load atomic bill: %v", err)
	}
	var revision models4splitus.AllocationRevision
	if err := db.Get(ctx, record.NewRecordWithData(dal4splitus.AllocationRevisionKey(spaceID, cmd.BillID, 1), &revision)); err != nil {
		t.Fatalf("load atomic revision: %v", err)
	}
	if bill.LatestDigest == "" || revision.AllocationDigest != bill.LatestDigest || revision.RecorderUserID != cmd.RecorderUserID {
		t.Fatalf("atomic bill/revision mismatch: bill=%+v revision=%+v", bill, revision)
	}
	if _, err = service.PostBill(ctx, spaceID, intent.OperationKey, cmd.RecorderUserID, Authorization{}); !errors.Is(err, errLostReply) {
		t.Fatalf("first post: %v", err)
	}
	stored := loadIntent(t, ctx, db, spaceID, intent.OperationKey)
	if stored.Status != contract4debtus.PostingStatusPosting || stored.AppliedReceipt != nil {
		t.Fatalf("lost reply state: %+v", stored)
	}
	restarted, err := NewService(db, exactAuthorizer{spaceID: spaceID, userID: cmd.RecorderUserID}, provider)
	if err != nil {
		t.Fatal(err)
	}
	applied, err := restarted.PostBill(ctx, spaceID, intent.OperationKey, cmd.RecorderUserID, Authorization{})
	if err != nil {
		t.Fatal(err)
	}
	if applied.Status != contract4debtus.PostingStatusApplied || applied.AppliedReceipt == nil {
		t.Fatalf("retry did not apply: %+v", applied)
	}
	if provider.callCount() != 2 {
		t.Fatalf("provider calls=%d, want 2", provider.callCount())
	}
	if _, err = restarted.PostBill(ctx, spaceID, intent.OperationKey, cmd.RecorderUserID, Authorization{}); err != nil {
		t.Fatal(err)
	}
	if provider.callCount() != 2 {
		t.Fatal("applied replay called provider again")
	}

	concurrentCommand := cmd
	concurrentCommand.BillID = "bill-real-concurrent"
	_, concurrentRequest, err := buildRevision(concurrentCommand)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, ref := range []*firestore.DocumentRef{
			client.Doc("spaces/" + spaceID + "/ext/splitus/" + models4splitus.BillsCollection + "/" + concurrentCommand.BillID),
			client.Doc("spaces/" + spaceID + "/ext/splitus/" + models4splitus.AllocationRevisionsCollection + "/" + dal4splitus.AllocationRevisionKey(spaceID, concurrentCommand.BillID, 1).ID.(string)),
			client.Doc("spaces/" + spaceID + "/ext/splitus/" + models4splitus.PostingIntentsCollection + "/" + dal4splitus.PostingIntentKey(spaceID, concurrentRequest.OperationKey).ID.(string)),
		} {
			_, _ = ref.Delete(context.Background())
		}
	})
	concurrentProvider := &alwaysAppliedProvider{}
	concurrentService, err := NewService(db, exactAuthorizer{spaceID: spaceID, userID: cmd.RecorderUserID}, concurrentProvider)
	if err != nil {
		t.Fatal(err)
	}
	concurrentIntent, err := concurrentService.SaveBill(ctx, concurrentCommand)
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			_, postErr := concurrentService.PostBill(ctx, spaceID, concurrentIntent.OperationKey, cmd.RecorderUserID, Authorization{})
			results <- postErr
		}()
	}
	close(start)
	for range 2 {
		if postErr := <-results; postErr != nil {
			t.Fatalf("concurrent post: %v", postErr)
		}
	}
	concurrentStored := loadIntent(t, ctx, db, spaceID, concurrentIntent.OperationKey)
	if concurrentStored.Status != contract4debtus.PostingStatusApplied || concurrentStored.AppliedReceipt == nil {
		t.Fatalf("concurrent posting did not converge: %+v", concurrentStored)
	}
	if concurrentProvider.callCount() < 1 || concurrentProvider.callCount() > 2 {
		t.Fatalf("concurrent provider calls=%d", concurrentProvider.callCount())
	}
}

type exactAuthorizer struct{ spaceID, userID string }

func (a exactAuthorizer) AuthorizeBillMutation(_ context.Context, tx dal.ReadwriteTransaction, request AuthorizationRequest) error {
	if tx == nil || request.SpaceID != a.spaceID || request.ActorID != a.userID {
		return ErrUnauthorized
	}
	return nil
}

var errLostReply = errors.New("simulated lost provider reply")

type lostReplyProvider struct {
	mu      sync.Mutex
	calls   int
	receipt *contract4debtus.SourceObligationsReceipt
}

func (p *lostReplyProvider) ReconcileSourceObligations(_ context.Context, r contract4debtus.ReconcileSourceObligationsRequest) (contract4debtus.ReconcileSourceObligationsResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	if p.receipt == nil {
		mapped := make([]contract4debtus.ObligationResult, len(r.DesiredLines))
		for i, l := range r.DesiredLines {
			mapped[i] = contract4debtus.ObligationResult{LineID: l.LineID, ObligationIDs: []string{"debtus-" + l.LineID}}
		}
		p.receipt = &contract4debtus.SourceObligationsReceipt{ReceiptID: "receipt-real-1", Source: r.Source, Revision: r.NewRevision, OperationKey: r.OperationKey, InputDigest: r.InputDigest, Obligations: mapped}
		return contract4debtus.ReconcileSourceObligationsResult{}, errLostReply
	}
	return contract4debtus.ReconcileSourceObligationsResult{PostingStatus: contract4debtus.PostingStatusApplied, AppliedReceipt: p.receipt}, nil
}
func (p *lostReplyProvider) GetSourceObligationsStatus(context.Context, contract4debtus.GetSourceObligationsStatusRequest) (contract4debtus.SourceObligationsStatus, error) {
	return contract4debtus.SourceObligationsStatus{}, errors.New("unused")
}
func (p *lostReplyProvider) ListSourceObligationActivities(context.Context, contract4debtus.ListSourceObligationActivitiesRequest) (contract4debtus.SourceObligationActivitiesPage, error) {
	return contract4debtus.SourceObligationActivitiesPage{}, errors.New("unused")
}
func (p *lostReplyProvider) callCount() int { p.mu.Lock(); defer p.mu.Unlock(); return p.calls }

type alwaysAppliedProvider struct {
	mu    sync.Mutex
	calls int
}

func (p *alwaysAppliedProvider) ReconcileSourceObligations(_ context.Context, request contract4debtus.ReconcileSourceObligationsRequest) (contract4debtus.ReconcileSourceObligationsResult, error) {
	p.mu.Lock()
	p.calls++
	p.mu.Unlock()
	mapped := make([]contract4debtus.ObligationResult, len(request.DesiredLines))
	for i, line := range request.DesiredLines {
		mapped[i] = contract4debtus.ObligationResult{LineID: line.LineID, ObligationIDs: []string{"debtus-" + line.LineID}}
	}
	receipt := &contract4debtus.SourceObligationsReceipt{ReceiptID: "receipt-concurrent", Source: request.Source, Revision: request.NewRevision, OperationKey: request.OperationKey, InputDigest: request.InputDigest, Obligations: mapped}
	return contract4debtus.ReconcileSourceObligationsResult{PostingStatus: contract4debtus.PostingStatusApplied, AppliedReceipt: receipt}, nil
}
func (*alwaysAppliedProvider) GetSourceObligationsStatus(context.Context, contract4debtus.GetSourceObligationsStatusRequest) (contract4debtus.SourceObligationsStatus, error) {
	return contract4debtus.SourceObligationsStatus{}, errors.New("unused")
}
func (*alwaysAppliedProvider) ListSourceObligationActivities(context.Context, contract4debtus.ListSourceObligationActivitiesRequest) (contract4debtus.SourceObligationActivitiesPage, error) {
	return contract4debtus.SourceObligationActivitiesPage{}, errors.New("unused")
}
func (p *alwaysAppliedProvider) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func loadIntent(t *testing.T, ctx context.Context, db dal.DB, spaceID, operationKey string) models4splitus.PostingIntent {
	t.Helper()
	var got models4splitus.PostingIntent
	r := record.NewRecordWithData(dal4splitus.PostingIntentKey(spaceID, operationKey), &got)
	if err := db.Get(ctx, r); err != nil {
		t.Fatal(err)
	}
	return got
}
