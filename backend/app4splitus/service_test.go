package app4splitus

import (
	"context"
	"errors"
	"testing"

	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/sneat-ext-contracts/debtus/contract4debtus"
	"github.com/sneat-co/splitus/backend/models4splitus"
)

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

type denyAuthorizer struct{}

func (denyAuthorizer) AuthorizeBillMutation(context.Context, dal.ReadwriteTransaction, string, string) error {
	return errors.New("denied")
}
