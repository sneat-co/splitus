package app4splitus

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/sneat-ext-contracts/calendarius/calendariusmodels"
	"github.com/sneat-co/sneat-ext-contracts/debtus/contract4debtus"
	"github.com/sneat-co/sneat-ext-contracts/splitus/contract4splitus"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
	"github.com/sneat-co/splitus/backend/dal4splitus"
	"github.com/sneat-co/splitus/backend/models4splitus"
)

func TestNewServiceRequiresEveryPort(t *testing.T) {
	t.Parallel()
	db, authorizer, debtus, gate := &faultDB{}, exactAuthorizer{}, &scriptedDebtus{}, activeWriterGate{}
	source := &mutableOccurrenceSource{}
	for want, build := range map[string]func() (*Service, error){
		"database":           func() (*Service, error) { return newServiceWithWriterGate(nil, authorizer, debtus, gate) },
		"authorizer":         func() (*Service, error) { return newServiceWithWriterGate(db, nil, debtus, gate) },
		"source obligations": func() (*Service, error) { return newServiceWithWriterGate(db, authorizer, nil, gate) },
		"writer gate":        func() (*Service, error) { return newServiceWithWriterGate(db, authorizer, debtus, nil) },
		"at most one": func() (*Service, error) {
			return newServiceWithWriterGate(db, authorizer, debtus, gate, source, source)
		},
		"non-nil": func() (*Service, error) { return newServiceWithWriterGate(db, authorizer, debtus, gate, nil) },
	} {
		service, err := build()
		if service != nil {
			t.Errorf("service without %s was created", want)
		}
		requireErrorContains(t, err, want)
	}
}

func TestBuildRevisionRejectsBillsThatDoNotReconcile(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		mutate func(*SaveBillCommand)
		want   string
	}{
		"currency":       {func(c *SaveBillCommand) { c.Currency = "eur" }, "three uppercase letters"},
		"zero total":     {func(c *SaveBillCommand) { c.TotalMinor = 0 }, "positive total and revision 1"},
		"later revision": {func(c *SaveBillCommand) { c.Revision = 2 }, "positive total and revision 1"},
		"duplicate":      {func(c *SaveBillCommand) { c.Participants[1].ContactID = "a" }, "unique with non-negative amounts"},
		"negative paid":  {func(c *SaveBillCommand) { c.Participants[1].PaidMinor = -1 }, "unique with non-negative amounts"},
		"negative owes":  {func(c *SaveBillCommand) { c.Participants[1].OwesMinor = -1 }, "unique with non-negative amounts"},
		"paid overflow":  {func(c *SaveBillCommand) { c.Participants[1].PaidMinor = math.MaxInt64 }, "paid total overflows"},
		"owed overflow":  {func(c *SaveBillCommand) { c.Participants[1].OwesMinor = math.MaxInt64 }, "owed total overflows"},
		"unpaid cent":    {func(c *SaveBillCommand) { c.Participants[0].PaidMinor-- }, "must equal bill total"},
		"unowed cent":    {func(c *SaveBillCommand) { c.Participants[0].OwesMinor-- }, "must equal bill total"},
		"one participant": {func(c *SaveBillCommand) {
			c.Participants = []models4splitus.ParticipantAllocation{{ContactID: "a", PaidMinor: 200, OwesMinor: 200}}
		}, "must equal bill total"},
		"control character": {func(c *SaveBillCommand) { c.BillID = "bill\n1" }, "control character"},
	} {
		cmd := validSaveCommand()
		tc.mutate(&cmd)
		_, _, err := buildRevision(cmd)
		if err == nil {
			t.Errorf("%s: invalid bill was accepted", name)
			continue
		}
		requireErrorContains(t, err, tc.want)
	}
}

func TestAllocateSettlesEveryBalanceExactly(t *testing.T) {
	t.Parallel()
	participants := []models4splitus.ParticipantAllocation{{ContactID: "a", PaidMinor: 70, OwesMinor: 20}, {ContactID: "b", PaidMinor: 30}, {ContactID: "c", OwesMinor: 60}, {ContactID: "d", OwesMinor: 20}}
	type transfer struct {
		from, to string
		amount   int64
	}
	var got []transfer
	for _, line := range allocate(billSpaceID, "EUR", participants) {
		got = append(got, transfer{line.Debtor.ContactID, line.Creditor.ContactID, line.AmountMinor})
	}
	want := []transfer{{"c", "a", 50}, {"c", "b", 10}, {"d", "b", 20}}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("transfers = %v, want %v", got, want)
	}
}

func TestSaveBillReportsClosedGateAndConflictingState(t *testing.T) {
	t.Parallel()
	ctx, cmd := context.Background(), validSaveCommand()
	save := func(db dal.DB, gate WriterGate) error {
		service, err := newServiceWithWriterGate(db, exactAuthorizer{spaceID: cmd.SpaceID, userID: cmd.RecorderUserID}, &scriptedDebtus{}, gate)
		if err != nil {
			t.Fatal(err)
		}
		_, err = service.SaveBill(ctx, cmd)
		return err
	}
	db := sneatcoretesting.NewInMemoryTestDB()
	if err := save(db, closedWriterGate{}); !errors.Is(err, ErrWriterDisabled) {
		t.Fatalf("closed gate error = %v", err)
	}
	// A bill of the same ID whose posting intent is unknown belongs to other data.
	putRecords(t, db, record.NewRecordWithData(dal4splitus.BillKey(cmd.SpaceID, cmd.BillID), &models4splitus.Bill{SpaceID: cmd.SpaceID, BillID: cmd.BillID}))
	if err := save(db, activeWriterGate{}); !errors.Is(err, ErrConflict) {
		t.Fatalf("existing bill error = %v", err)
	}
}

func TestSaveBillClassifiesOccurrenceSourceReplies(t *testing.T) {
	t.Parallel()
	outage := errors.New("Calendarius is down")
	for name, tc := range map[string]struct {
		source FinancialOccurrenceSource
		mutate func(*SaveBillCommand)
		want   error
		text   string
	}{
		"no source":    {text: "source is unavailable"},
		"unauthorized": {source: &mutableOccurrenceSource{err: calendariusmodels.ErrFinancialOccurrenceUnauthorized}, want: ErrUnauthorized},
		"outage":       {source: &mutableOccurrenceSource{err: outage}, want: outage, text: "resolve Calendarius financial occurrence"},
		"price without identity": {source: occurrenceWith(func(c *calendariusmodels.FinancialOccurrenceCandidate) { c.PriceID = "" }),
			text: "lacks auditable price identity"},
		"expected amount of an ambiguous price": {source: occurrenceWith(func(c *calendariusmodels.FinancialOccurrenceCandidate) {
			c.PricingAvailability = calendariusmodels.FinancialPricingAmbiguous
		}), want: ErrConflict, text: "pricing is unavailable"},
		"unknown availability": {source: occurrenceWith(func(c *calendariusmodels.FinancialOccurrenceCandidate) { c.PricingAvailability = "maybe" }),
			text: "pricing availability is invalid"},
		"charge: unauthorized":   {source: &agreementChargeSource{chargeErr: calendariusmodels.ErrFinancialOccurrenceUnauthorized}, want: ErrUnauthorized},
		"charge: too many":       {source: &agreementChargeSource{chargeErr: calendariusmodels.ErrFinancialOccurrenceQueryTooBroad}, want: contract4splitus.ErrInvalidRequest},
		"charge: outage":         {source: &agreementChargeSource{chargeErr: outage}, want: outage, text: "resolve Calendarius financial agreement charge"},
		"charge: invalid":        {source: &agreementChargeSource{}, text: "invalid Calendarius financial agreement charge"},
		"charge: invalid period": {source: &agreementChargeSource{}, mutate: func(c *SaveBillCommand) { c.Utility.Period.StartDate = "September" }, want: contract4splitus.ErrInvalidRequest, text: "invalid utility period"},
	} {
		t.Run(name, func(t *testing.T) {
			db, cmd := sneatcoretesting.NewInMemoryTestDB(), recurringSaveCommand(billSpaceID, billID1, 12000)
			if tc.mutate != nil {
				tc.mutate(&cmd)
			}
			var sources []FinancialOccurrenceSource
			if tc.source != nil {
				sources = append(sources, tc.source)
			}
			service, err := NewService(db, exactAuthorizer{spaceID: billSpaceID, userID: cmd.RecorderUserID}, &scriptedDebtus{}, sources...)
			if err != nil {
				t.Fatal(err)
			}
			_, err = service.SaveBill(context.Background(), cmd)
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			requireErrorContains(t, err, tc.text)
			if err = db.Get(context.Background(), record.NewRecordWithData(dal4splitus.BillKey(billSpaceID, billID1), new(models4splitus.Bill))); !record.IsNotFound(err) {
				t.Fatalf("rejected bill was stored: %v", err)
			}
		})
	}
}

func occurrenceWith(mutate func(*calendariusmodels.FinancialOccurrenceCandidate)) *mutableOccurrenceSource {
	source := &mutableOccurrenceSource{candidate: availableCandidate("electricity-plan", "EUR", 12000)}
	mutate(&source.candidate)
	return source
}

func TestSaveBillAcceptsAnOccurrenceWithoutAUsablePrice(t *testing.T) {
	t.Parallel()
	db, cmd := sneatcoretesting.NewInMemoryTestDB(), recurringSaveCommand(billSpaceID, billID1, 0)
	cmd.RecurringOccurrence.ExpectedMinor, cmd.RecurringOccurrence.ExpectedComparison = nil, "not_available"
	source := occurrenceWith(func(c *calendariusmodels.FinancialOccurrenceCandidate) {
		c.PricingAvailability, c.ExpectedMinor = calendariusmodels.FinancialPricingUnsupported, nil
	})
	service, err := NewService(db, exactAuthorizer{spaceID: billSpaceID, userID: cmd.RecorderUserID}, &scriptedDebtus{}, source)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.SaveBill(context.Background(), cmd); err != nil {
		t.Fatal(err)
	}
	var stored models4splitus.Bill
	if err = db.Get(context.Background(), record.NewRecordWithData(dal4splitus.BillKey(billSpaceID, billID1), &stored)); err != nil || len(stored.ResolvedSourceEffects) != 0 || stored.RecurringOccurrence.HappeningID != "electricity-plan" {
		t.Fatalf("stored bill = %+v, err = %v", stored, err)
	}
}

// switchedAuthorizer can lose its authority during a command.
type switchedAuthorizer struct{ err error }

func (a *switchedAuthorizer) AuthorizeBillMutation(context.Context, dal.ReadwriteTransaction, AuthorizationRequest) error {
	return a.err
}

// savedBill stores a bill that is ready to be posted.
func savedBill(t *testing.T) (dal.DB, *scriptedDebtus, *switchedAuthorizer, *Service) {
	t.Helper()
	db, debtus, authorizer := sneatcoretesting.NewInMemoryTestDB(), &scriptedDebtus{}, &switchedAuthorizer{}
	service, err := NewService(db, authorizer, debtus)
	if err != nil {
		t.Fatal(err)
	}
	cmd := validSaveCommand()
	cmd.SpaceID, cmd.BillID = billSpaceID, billID1
	if _, err = service.SaveBill(context.Background(), cmd); err != nil {
		t.Fatal(err)
	}
	return db, debtus, authorizer, service
}

func post(service *Service) (models4splitus.PostingIntent, error) {
	return service.PostBill(context.Background(), billSpaceID, billOperationKey(billSpaceID, billID1, 1), "user-1", Authorization{})
}

func TestPostBillRejectsInconsistentStoredStateBeforeDebtus(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		corrupt func(*testing.T, dal.DB, *Service)
		want    error
		text    string
	}{
		"closed gate": {corrupt: func(_ *testing.T, _ dal.DB, s *Service) { s.gate = closedWriterGate{} }, want: ErrWriterDisabled},
		"missing bill": {corrupt: func(t *testing.T, db dal.DB, _ *Service) {
			deleteStored(t, db, dal4splitus.BillKey(billSpaceID, billID1))
		}, want: record.ErrRecordNotFound},
		"intent of another recorder": {corrupt: func(t *testing.T, db dal.DB, _ *Service) {
			changeIntent(t, db, func(i *models4splitus.PostingIntent) { i.RecorderUserID = "user-2" })
		}, want: ErrConflict},
		"bill with another allocation": {corrupt: func(t *testing.T, db dal.DB, _ *Service) {
			changeBill(t, db, func(b *models4splitus.Bill) { b.LatestDigest = "other" })
		}, want: ErrConflict},
		"no revision": {corrupt: func(t *testing.T, db dal.DB, _ *Service) {
			changeBill(t, db, func(b *models4splitus.Bill) { b.LatestRevision = 0 })
			changeIntent(t, db, func(i *models4splitus.PostingIntent) { i.Revision = 0 })
		}, text: "invalid revision"},
		"changed amount": {corrupt: func(t *testing.T, db dal.DB, _ *Service) {
			changeIntent(t, db, func(i *models4splitus.PostingIntent) { i.DesiredLines[0].AmountMinor++ })
		}, want: contract4debtus.ErrDigestMismatch, text: "invalid persisted Splitus posting intent"},
	} {
		t.Run(name, func(t *testing.T) {
			db, debtus, _, service := savedBill(t)
			tc.corrupt(t, db, service)
			_, err := post(service)
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			requireErrorContains(t, err, tc.text)
			if debtus.receipt.ReceiptID != "" {
				t.Fatal("inconsistent intent reached Debtus")
			}
		})
	}
}

func TestPostBillRechecksStateAfterDebtusReplies(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		during func(*testing.T, dal.DB, *switchedAuthorizer, *Service)
		want   error // nil when the posting converges
	}{
		"authority revoked": {func(_ *testing.T, _ dal.DB, a *switchedAuthorizer, _ *Service) { a.err = errors.New("revoked") }, ErrUnauthorized},
		"intent deleted": {func(t *testing.T, db dal.DB, _ *switchedAuthorizer, _ *Service) {
			deleteStored(t, db, dal4splitus.PostingIntentKey(billSpaceID, billOperationKey(billSpaceID, billID1, 1)))
		}, record.ErrRecordNotFound},
		"intent changed": {func(t *testing.T, db dal.DB, _ *switchedAuthorizer, _ *Service) {
			changeIntent(t, db, func(i *models4splitus.PostingIntent) { i.InputDigest = "other" })
		}, ErrConflict},
		"bill deleted": {func(t *testing.T, db dal.DB, _ *switchedAuthorizer, _ *Service) {
			deleteStored(t, db, dal4splitus.BillKey(billSpaceID, billID1))
		}, record.ErrRecordNotFound},
		"bill changed": {func(t *testing.T, db dal.DB, _ *switchedAuthorizer, _ *Service) {
			changeBill(t, db, func(b *models4splitus.Bill) { b.LatestDigest = "other" })
		}, ErrConflict},
		"another worker applied the same receipt": {func(t *testing.T, _ dal.DB, _ *switchedAuthorizer, s *Service) {
			if _, err := post(s); err != nil {
				t.Error(err)
			}
		}, nil},
		"another worker applied another receipt": {func(t *testing.T, db dal.DB, _ *switchedAuthorizer, s *Service) {
			if _, err := post(s); err != nil {
				t.Error(err)
			}
			changeIntent(t, db, func(i *models4splitus.PostingIntent) { i.AppliedReceipt.ReceiptID = "another" })
		}, ErrConflict},
	} {
		t.Run(name, func(t *testing.T) {
			db, debtus, authorizer, service := savedBill(t)
			debtus.during = func() {
				debtus.during = nil
				tc.during(t, db, authorizer, service)
			}
			intent, err := post(service)
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if tc.want == nil && (intent.Status != contract4debtus.PostingStatusApplied || intent.AppliedReceipt == nil) {
				t.Fatalf("intent = %+v", intent)
			}
		})
	}
}

func TestPostBillKeepsRejectedPostingsForAttention(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		reply func(*contract4debtus.ReconcileSourceObligationsResult) error
		want  string
	}{
		"request rejected": {func(result *contract4debtus.ReconcileSourceObligationsResult) error {
			*result = contract4debtus.ReconcileSourceObligationsResult{}
			return contract4debtus.ErrOperationClash
		}, contract4debtus.ErrOperationClash.Error()},
		"proof of another revision": {func(result *contract4debtus.ReconcileSourceObligationsResult) error {
			receipt := *result.AppliedReceipt
			receipt.Revision++
			result.AppliedReceipt = &receipt
			return nil
		}, "structurally invalid posting proof"},
	} {
		t.Run(name, func(t *testing.T) {
			db, debtus, _, service := savedBill(t)
			debtus.reply = tc.reply
			intent, err := post(service)
			if err != nil || intent.Status != contract4debtus.PostingStatusAttention || intent.AppliedReceipt != nil {
				t.Fatalf("intent = %+v, err = %v", intent, err)
			}
			requireErrorContains(t, errors.New(intent.AttentionReason), tc.want)
			var bill models4splitus.Bill
			if err = db.Get(context.Background(), record.NewRecordWithData(dal4splitus.BillKey(billSpaceID, billID1), &bill)); err != nil || bill.PostingStatus != intent.Status || bill.AttentionReason != intent.AttentionReason {
				t.Fatalf("bill = %+v, err = %v", bill, err)
			}
		})
	}
}

func TestValidatePostingResultRequiresCompleteProof(t *testing.T) {
	t.Parallel()
	cmd := validSaveCommand()
	cmd.Participants = []models4splitus.ParticipantAllocation{{ContactID: "a", PaidMinor: 200}, {ContactID: "b", OwesMinor: 100}, {ContactID: "c", OwesMinor: 100}}
	_, request, err := buildRevision(cmd)
	if err != nil {
		t.Fatal(err)
	}
	line0, line1 := request.DesiredLines[0].LineID, request.DesiredLines[1].LineID
	valid := func() contract4debtus.ReconcileSourceObligationsResult {
		return contract4debtus.ReconcileSourceObligationsResult{PostingStatus: contract4debtus.PostingStatusApplied, AppliedReceipt: &contract4debtus.SourceObligationsReceipt{
			ReceiptID: "receipt", Source: request.Source, Revision: request.NewRevision, OperationKey: request.OperationKey, InputDigest: request.InputDigest,
			Obligations: []contract4debtus.ObligationResult{{LineID: line0, ObligationIDs: []string{"debt-0"}}, {LineID: line1, ObligationIDs: []string{"debt-1"}}},
		}}
	}
	if err = validatePostingResult(request, valid()); err != nil {
		t.Fatal(err)
	}
	if err = validatePostingResult(request, contract4debtus.ReconcileSourceObligationsResult{PostingStatus: contract4debtus.PostingStatusPosting}); err != nil {
		t.Fatalf("posting in progress needs no proof: %v", err)
	}
	for name, tc := range map[string]struct {
		mutate func(*contract4debtus.ReconcileSourceObligationsResult)
		want   string
	}{
		"no receipt":        {func(r *contract4debtus.ReconcileSourceObligationsResult) { r.AppliedReceipt = nil }, "immutable receipt"},
		"another operation": {func(r *contract4debtus.ReconcileSourceObligationsResult) { r.AppliedReceipt.OperationKey = "x" }, "does not match posting intent"},
		"receipt ID":        {func(r *contract4debtus.ReconcileSourceObligationsResult) { r.AppliedReceipt.ReceiptID = "a/b" }, "receiptID"},
		"line ID":           {func(r *contract4debtus.ReconcileSourceObligationsResult) { r.AppliedReceipt.Obligations[0].LineID = "" }, "lineID"},
		"unknown line": {func(r *contract4debtus.ReconcileSourceObligationsResult) {
			r.AppliedReceipt.Obligations[0].LineID = "x"
		}, "invalid obligation mapping"},
		"line without debt": {func(r *contract4debtus.ReconcileSourceObligationsResult) {
			r.AppliedReceipt.Obligations[0].ObligationIDs = nil
		}, "invalid obligation mapping"},
		"repeated line": {func(r *contract4debtus.ReconcileSourceObligationsResult) {
			r.AppliedReceipt.Obligations[1].LineID = line0
		}, "repeats obligation line"},
		"obligation ID": {func(r *contract4debtus.ReconcileSourceObligationsResult) {
			r.AppliedReceipt.Obligations[0].ObligationIDs[0] = ""
		}, "obligationID"},
		"debt shared by lines": {func(r *contract4debtus.ReconcileSourceObligationsResult) {
			r.AppliedReceipt.Obligations[1].ObligationIDs[0] = "debt-0"
		}, "repeats obligation ID"},
		"line without a result": {func(r *contract4debtus.ReconcileSourceObligationsResult) {
			r.AppliedReceipt.Obligations = r.AppliedReceipt.Obligations[:1]
		}, "omits an obligation line"},
	} {
		result := valid()
		tc.mutate(&result)
		if err := validatePostingResult(request, result); err == nil {
			t.Errorf("%s: invalid proof was accepted", name)
		} else {
			requireErrorContains(t, err, tc.want)
		}
	}
}

func TestSameReceiptIgnoresOnlyLineOrder(t *testing.T) {
	t.Parallel()
	receipt := func(obligations ...contract4debtus.ObligationResult) contract4debtus.SourceObligationsReceipt {
		return contract4debtus.SourceObligationsReceipt{ReceiptID: "receipt", Revision: 1, Obligations: obligations}
	}
	a, b := contract4debtus.ObligationResult{LineID: "a", ObligationIDs: []string{"1"}}, contract4debtus.ObligationResult{LineID: "b", ObligationIDs: []string{"2"}}
	stored := receiptToStored(receipt(a, b))
	reordered, renamed, regrouped, reassigned := receipt(b, a), receipt(a, b), receipt(a, contract4debtus.ObligationResult{LineID: "b", ObligationIDs: []string{"2", "3"}}), receipt(a, contract4debtus.ObligationResult{LineID: "b", ObligationIDs: []string{"3"}})
	renamed.ReceiptID = "another"
	for name, tc := range map[string]struct {
		receipt *contract4debtus.SourceObligationsReceipt
		want    bool
	}{"reordered": {&reordered, true}, "missing": {nil, false}, "another ID": {&renamed, false}, "one more debt": {&regrouped, false}, "another debt": {&reassigned, false}} {
		if got := sameReceipt(stored, tc.receipt); got != tc.want {
			t.Errorf("%s: sameReceipt = %v", name, got)
		}
	}
}
