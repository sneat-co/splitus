package app4splitus

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/sneat-ext-contracts/debtus/contract4debtus"
	"github.com/sneat-co/splitus/backend/models4splitus"
)

func validSaveCommand() SaveBillCommand {
	return SaveBillCommand{SpaceID: "space_1", BillID: "bill-1", Currency: "EUR", TotalMinor: 200, RecorderUserID: "user-1", Revision: 1, Participants: []models4splitus.ParticipantAllocation{{ContactID: "a", PaidMinor: 200, OwesMinor: 100}, {ContactID: "b", OwesMinor: 100}}}
}

func TestNewServiceFailsClosedWithoutPorts(t *testing.T) {
	if _, err := NewService(nil, nil, nil); err == nil {
		t.Fatal("missing database accepted")
	}
}

func TestBuildRevisionSeparatesRecorderFromPayersAndIsDeterministic(t *testing.T) {
	base := SaveBillCommand{SpaceID: "space_1", BillID: "bill-1", Currency: "EUR", TotalMinor: 900, RecorderUserID: "recorder-user", Revision: 1, Participants: []models4splitus.ParticipantAllocation{
		{ContactID: "payer-b", PaidMinor: 300, OwesMinor: 300},
		{ContactID: "debtor", PaidMinor: 0, OwesMinor: 300},
		{ContactID: "payer-a", PaidMinor: 600, OwesMinor: 300},
	}}
	rev1, req1, err := buildRevision(base)
	if err != nil {
		t.Fatal(err)
	}
	base.Participants[0], base.Participants[2] = base.Participants[2], base.Participants[0]
	rev2, req2, err := buildRevision(base)
	if err != nil {
		t.Fatal(err)
	}
	if rev1.AllocationDigest != rev2.AllocationDigest || req1.InputDigest != req2.InputDigest {
		t.Fatal("input ordering changed durable identity")
	}
	if len(req1.DesiredLines) != 1 {
		t.Fatalf("got %d lines, want 1", len(req1.DesiredLines))
	}
	line := req1.DesiredLines[0]
	if line.Debtor.ContactID != "debtor" || line.Creditor.ContactID != "payer-a" || line.AmountMinor != 300 {
		t.Fatalf("unexpected line: %+v", line)
	}
	if line.Debtor.ContactID == base.RecorderUserID || line.Creditor.ContactID == base.RecorderUserID {
		t.Fatal("recorder was used as a financial party")
	}
}

func TestBuildRevisionAllowsZeroNetObligations(t *testing.T) {
	_, req, err := buildRevision(SaveBillCommand{SpaceID: "space_1", BillID: "bill-1", Currency: "EUR", TotalMinor: 200, RecorderUserID: "user-1", Revision: 1, Participants: []models4splitus.ParticipantAllocation{{ContactID: "a", PaidMinor: 100, OwesMinor: 100}, {ContactID: "b", PaidMinor: 100, OwesMinor: 100}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(req.DesiredLines) != 0 {
		t.Fatalf("got %d lines", len(req.DesiredLines))
	}
	result := contract4debtus.ReconcileSourceObligationsResult{PostingStatus: contract4debtus.PostingStatusApplied, AppliedReceipt: &contract4debtus.SourceObligationsReceipt{ReceiptID: "zero-net-receipt", Source: req.Source, Revision: req.NewRevision, OperationKey: req.OperationKey, InputDigest: req.InputDigest}}
	if err := validatePostingResult(req, result); err != nil {
		t.Fatalf("valid zero-net receipt rejected: %v", err)
	}
}

func TestValidatePostingResultRejectsMissingAndDuplicateProof(t *testing.T) {
	_, req, err := buildRevision(SaveBillCommand{SpaceID: "space_1", BillID: "bill-1", Currency: "EUR", TotalMinor: 200, RecorderUserID: "user-1", Revision: 1, Participants: []models4splitus.ParticipantAllocation{{ContactID: "a", PaidMinor: 200, OwesMinor: 100}, {ContactID: "b", PaidMinor: 0, OwesMinor: 100}}})
	if err != nil {
		t.Fatal(err)
	}
	result := func(obligations []contract4debtus.ObligationResult) contract4debtus.ReconcileSourceObligationsResult {
		return contract4debtus.ReconcileSourceObligationsResult{PostingStatus: contract4debtus.PostingStatusApplied, AppliedReceipt: &contract4debtus.SourceObligationsReceipt{ReceiptID: "receipt-1", Source: req.Source, Revision: req.NewRevision, OperationKey: req.OperationKey, InputDigest: req.InputDigest, Obligations: obligations}}
	}
	if err := validatePostingResult(req, result(nil)); err == nil {
		t.Fatal("missing mapping accepted")
	}
	id := req.DesiredLines[0].LineID
	if err := validatePostingResult(req, result([]contract4debtus.ObligationResult{{LineID: id, ObligationIDs: []string{"same", "same"}}})); err == nil {
		t.Fatal("duplicate obligation ID accepted")
	}
}

func TestSaveBillRejectsUnsafeIDsAndUnboundedParticipantsBeforePorts(t *testing.T) {
	invalidUTF8 := string([]byte{0xff})
	tests := []struct {
		name   string
		mutate func(*SaveBillCommand)
	}{
		{"space", func(c *SaveBillCommand) { c.SpaceID = "bad-space" }},
		{"space reserved", func(c *SaveBillCommand) { c.SpaceID = "__space__" }},
		{"bill slash", func(c *SaveBillCommand) { c.BillID = "bad/bill" }},
		{"bill dot", func(c *SaveBillCommand) { c.BillID = "." }},
		{"bill reserved", func(c *SaveBillCommand) { c.BillID = "__bill__" }},
		{"bill invalid UTF-8", func(c *SaveBillCommand) { c.BillID = invalidUTF8 }},
		{"recorder slash", func(c *SaveBillCommand) { c.RecorderUserID = "bad/user" }},
		{"recorder reserved", func(c *SaveBillCommand) { c.RecorderUserID = "__user__" }},
		{"contact slash", func(c *SaveBillCommand) { c.Participants[0].ContactID = "bad/contact" }},
		{"contact dot", func(c *SaveBillCommand) { c.Participants[0].ContactID = ".." }},
		{"contact reserved", func(c *SaveBillCommand) { c.Participants[0].ContactID = "__contact__" }},
		{"contact invalid UTF-8", func(c *SaveBillCommand) { c.Participants[0].ContactID = invalidUTF8 }},
		{"participant cap", func(c *SaveBillCommand) {
			c.Participants = make([]models4splitus.ParticipantAllocation, MaxBillParticipants+1)
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cmd := validSaveCommand()
			tc.mutate(&cmd)
			db, auth, provider := &countingDB{}, &countingAuthorizer{}, &lostReplyProvider{}
			s := &Service{db: db, authorizer: auth, obligations: provider}
			if _, err := s.SaveBill(context.Background(), cmd); err == nil {
				t.Fatal("invalid command accepted")
			}
			if db.calls != 0 || auth.calls != 0 || provider.callCount() != 0 {
				t.Fatalf("invalid command reached ports: db=%d auth=%d provider=%d", db.calls, auth.calls, provider.callCount())
			}
		})
	}
}

func TestPostBillRejectsUnsafeIDsBeforePorts(t *testing.T) {
	invalidUTF8 := string([]byte{0xff})
	tests := []struct{ name, spaceID, operationKey, recorder string }{
		{"space", "bad-space", "operation", "user"},
		{"space reserved", "__space__", "operation", "user"},
		{"empty operation", "space_1", "", "user"},
		{"long operation", "space_1", strings.Repeat("x", 513), "user"},
		{"operation invalid UTF-8", "space_1", invalidUTF8, "user"},
		{"recorder slash", "space_1", "operation", "bad/user"},
		{"recorder dot", "space_1", "operation", "."},
		{"recorder reserved", "space_1", "operation", "__user__"},
		{"recorder invalid UTF-8", "space_1", "operation", invalidUTF8},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db, auth, provider := &countingDB{}, &countingAuthorizer{}, &lostReplyProvider{}
			s := &Service{db: db, authorizer: auth, obligations: provider}
			if _, err := s.PostBill(context.Background(), tc.spaceID, tc.operationKey, tc.recorder, Authorization{}); err == nil {
				t.Fatal("invalid request accepted")
			}
			if db.calls != 0 || auth.calls != 0 || provider.callCount() != 0 {
				t.Fatalf("invalid request reached ports: db=%d auth=%d provider=%d", db.calls, auth.calls, provider.callCount())
			}
		})
	}
}

type countingDB struct {
	dal.DB
	calls int
}

func TestAuthorityOperationsRejectInvalidSpaceBeforePorts(t *testing.T) {
	for _, spaceID := range []string{"bad-space", "__reserved__"} {
		t.Run(spaceID, func(t *testing.T) {
			db, auth := &countingDB{}, &countingAuthorizer{}
			s := &Service{db: db, authorizer: auth, now: time.Now}
			_, grantErr := s.GrantBillEditor(context.Background(), GrantEditorCommand{SpaceID: spaceID, AdminUserID: "admin", EditorUserID: "editor", Revision: 1, ExpiresAt: time.Now().Add(time.Hour)})
			_, readErr := s.ReadBill(context.Background(), ReadBillCommand{SpaceID: spaceID, BillID: "bill", ReaderUserID: "reader"})
			if grantErr == nil || readErr == nil {
				t.Fatalf("invalid Space accepted: grant=%v read=%v", grantErr, readErr)
			}
			if db.calls != 0 || auth.calls != 0 {
				t.Fatalf("invalid Space reached ports: db=%d auth=%d", db.calls, auth.calls)
			}
		})
	}
}

func (d *countingDB) RunReadwriteTransaction(context.Context, dal.RWTxWorker, ...dal.TransactionOption) error {
	d.calls++
	return errors.New("unexpected database call")
}

type countingAuthorizer struct{ calls int }

func (a *countingAuthorizer) AuthorizeBillMutation(context.Context, dal.ReadwriteTransaction, AuthorizationRequest) error {
	a.calls++
	return errors.New("unexpected authorizer call")
}
