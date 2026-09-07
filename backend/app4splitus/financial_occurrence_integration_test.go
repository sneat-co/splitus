package app4splitus

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/sneat-core-modules/spaceus/dbo4spaceus"
	"github.com/sneat-co/sneat-ext-contracts/calendarius/calendariusmodels"
	"github.com/sneat-co/sneat-ext-contracts/splitus/contract4splitus"
	"github.com/sneat-co/sneat-go-core/coretypes"
	"github.com/sneat-co/sneat-go-core/facade"
	"github.com/sneat-co/sneat-go-core/models/dbmodels"
	"github.com/sneat-co/splitus/backend/dal4splitus"
	"github.com/sneat-co/splitus/backend/models4splitus"
)

type mutableOccurrenceSource struct {
	candidate calendariusmodels.FinancialOccurrenceCandidate
	err       error
	calls     int
}

type agreementChargeSource struct {
	mutableOccurrenceSource
	charge                  calendariusmodels.FinancialAgreementChargeFact
	chargeErr               error
	chargeCalls             int
	ignoreRequestedChargeID bool
}

func (s *agreementChargeSource) ResolveFinancialAgreementCharge(_ context.Context, tx dal.ReadwriteTransaction, actor string, query calendariusmodels.FinancialAgreementChargeQuery, happeningID, occurrenceID, chargeID string) (calendariusmodels.FinancialAgreementChargeFact, error) {
	s.chargeCalls++
	if tx == nil || actor == "" || query.ReportingSpaceID == "" || happeningID == "" || occurrenceID == "" {
		return calendariusmodels.FinancialAgreementChargeFact{}, errors.New("invalid agreement charge resolver context")
	}
	if chargeID != "" && s.charge.ChargeID != chargeID && !s.ignoreRequestedChargeID {
		return calendariusmodels.FinancialAgreementChargeFact{}, calendariusmodels.ErrFinancialOccurrenceNotFound
	}
	return s.charge, s.chargeErr
}

func (s *mutableOccurrenceSource) ResolveFinancialOccurrence(_ context.Context, tx dal.ReadwriteTransaction, actor string, query calendariusmodels.FinancialOccurrenceQuery, occurrenceID string) (calendariusmodels.FinancialOccurrenceCandidate, error) {
	s.calls++
	if tx == nil || actor == "" || query.SpaceID == "" || occurrenceID == "" {
		return calendariusmodels.FinancialOccurrenceCandidate{}, errors.New("invalid resolver context")
	}
	return s.candidate, s.err
}

func recurringSaveCommand(spaceID, billID string, expected int64) SaveBillCommand {
	return SaveBillCommand{
		SpaceID: spaceID, BillID: billID, Title: "Electricity", BillKind: "utility", Currency: "EUR", TotalMinor: 12534,
		RecorderUserID: "recorder-user", Revision: 1,
		Participants:        []models4splitus.ParticipantAllocation{{ContactID: "payer", PaidMinor: 12534, OwesMinor: 6267}, {ContactID: "flatmate", OwesMinor: 6267}},
		Utility:             &models4splitus.UtilityDetails{UtilityKind: "electricity", Period: models4splitus.BillingPeriod{StartDate: "2026-09-01", EndDate: "2026-09-30"}},
		RecurringOccurrence: &models4splitus.RecurringOccurrence{HappeningID: "electricity-plan", OccurrenceID: "month:2026-09", ExpectedMinor: &expected, ExpectedComparison: "increased"},
	}
}

func TestSaveBillValidatesFinancialOccurrenceAtomicallyAndSkipsChangedSourceOnReplay(t *testing.T) {
	ctx, db := newTestDALgoDB(t)
	spaceID := fmt.Sprintf("src%d", time.Now().UnixNano())
	cmd := recurringSaveCommand(spaceID, "bill-source-1", 12000)
	expected := int64(12000)
	source := &mutableOccurrenceSource{candidate: availableCandidate("electricity-plan", "EUR", expected)}
	source.candidate.CancellationFinancialEffect = "unknown"
	source.candidate.AssetIDs = []string{"home-1"}
	source.candidate.ContactLinks = []calendariusmodels.FinancialOccurrenceContactLink{{ContactID: "child-1", Roles: []string{"participant"}}}
	service, err := NewService(db, exactAuthorizer{spaceID: spaceID, userID: cmd.RecorderUserID}, &lostReplyProvider{}, source)
	if err != nil {
		t.Fatal(err)
	}
	_, posting, err := buildRevision(cmd)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		deleteDALgoKeys(t, db, dal4splitus.BillKey(spaceID, cmd.BillID), dal4splitus.AllocationRevisionKey(spaceID, cmd.BillID, 1), dal4splitus.PostingIntentKey(spaceID, posting.OperationKey))
	})
	first, err := service.SaveBill(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	if source.calls != 1 {
		t.Fatalf("source calls = %d", source.calls)
	}
	stored := new(models4splitus.Bill)
	if err := db.Get(ctx, record.NewRecordWithData(dal4splitus.BillKey(spaceID, cmd.BillID), stored)); err != nil {
		t.Fatal(err)
	}
	if len(stored.ResolvedSourceEffects) != 1 || stored.ResolvedSourceEffects[0].PriceID != "price-1" || stored.ResolvedSourceEffects[0].PriceRevision != 3 || stored.ResolvedSourceEffects[0].ExpectedMinor != expected || !stored.ResolvedSourceEffects[0].SourceAttributionCaptured {
		t.Fatalf("resolved source snapshot = %+v", stored.ResolvedSourceEffects)
	}
	if len(stored.ResolvedSourceEffects[0].AssetIDs) != 1 || stored.ResolvedSourceEffects[0].AssetIDs[0] != "home-1" || len(stored.ResolvedSourceEffects[0].ContactLinks) != 1 || stored.ResolvedSourceEffects[0].ContactLinks[0].ContactID != "child-1" {
		t.Fatalf("resolved source attribution = %+v", stored.ResolvedSourceEffects[0])
	}
	corrected := int64(13000)
	source.candidate.ExpectedMinor = &corrected
	source.candidate.AssetIDs[0] = "changed-home"
	source.candidate.ContactLinks[0].Roles[0] = "teacher"
	replayed, err := service.SaveBill(ctx, cmd)
	if err != nil || replayed.InputDigest != first.InputDigest {
		t.Fatalf("replay = %+v, %v", replayed, err)
	}
	if source.calls != 1 {
		t.Fatalf("replay revalidated mutable source, calls = %d", source.calls)
	}
	storedAfterReplay := new(models4splitus.Bill)
	if err := db.Get(ctx, record.NewRecordWithData(dal4splitus.BillKey(spaceID, cmd.BillID), storedAfterReplay)); err != nil {
		t.Fatal(err)
	}
	if storedAfterReplay.ResolvedSourceEffects[0].AssetIDs[0] != "home-1" || storedAfterReplay.ResolvedSourceEffects[0].ContactLinks[0].Roles[0] != "participant" {
		t.Fatalf("replay mutated captured source attribution: %+v", storedAfterReplay.ResolvedSourceEffects[0])
	}
}

func TestSaveBillCapturesExactFinancialAgreementChargeAndDoesNotRevalidateReplay(t *testing.T) {
	ctx, db := newTestDALgoDB(t)
	spaceID := fmt.Sprintf("agr%d", time.Now().UnixNano())
	cmd := recurringSaveCommand(spaceID, "bill-agreement-source", 12000)
	cmd.TotalMinor = 10000
	cmd.Participants = []models4splitus.ParticipantAllocation{{ContactID: "payer", PaidMinor: 10000, OwesMinor: 6000}, {ContactID: "flatmate", OwesMinor: 4000}}
	expected := int64(12000)
	scope := calendariusmodels.FinancialEnrollmentScope{Kind: "whole_happening", Subjects: []calendariusmodels.FinancialEnrollmentSubjectRef{}}
	source := &agreementChargeSource{charge: calendariusmodels.FinancialAgreementChargeFact{
		OwnerSpaceID: spaceID, ReportingSpaceID: spaceID, AgreementID: "agreement-1", EnrollmentID: "enrollment-1", EnrollmentScope: &scope,
		HappeningID: "electricity-plan", Title: "Electricity", Regular: true, AgreementRevision: 2, TermsRevision: 2,
		ChargeID: "charge-2026-09", OccurrenceID: "month:2026-09", Direction: calendariusmodels.FinancialChargeDirectionExpense,
		AmountMinor: &expected, Currency: "EUR", EconomicPeriod: calendariusmodels.FinancialChargePeriod{StartDate: "2026-09-01", EndDate: "2026-09-30"},
		TemporalBasis: calendariusmodels.FinancialChargeBasisContractPeriod, BillingTiming: calendariusmodels.FinancialChargeBillingUnknown,
		OwnerTimezone: "Europe/Dublin", InvoiceReconciliationEligible: true,
		AcceptedPrice:       calendariusmodels.AcceptedPriceTerms{PriceID: "monthly-price", PriceRevision: 4, AmountMinor: expected, Currency: "EUR", Quantity: 1, Term: calendariusmodels.FinancialCommitmentTerm{Unit: "month", Length: 1}},
		ContactAttributions: []calendariusmodels.FinancialAttribution{{ID: "child-1", AmountMinor: expected}},
		AssetAttributions:   []calendariusmodels.FinancialAttribution{{ID: "home-1", AmountMinor: expected}},
		Status:              calendariusmodels.FinancialChargeStatusAvailable, Diagnostics: []string{},
	}}
	service, err := NewService(db, exactAuthorizer{spaceID: spaceID, userID: cmd.RecorderUserID}, &lostReplyProvider{}, source)
	if err != nil {
		t.Fatal(err)
	}
	_, posting, err := buildRevision(cmd)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		deleteDALgoKeys(t, db, dal4splitus.BillKey(spaceID, cmd.BillID), dal4splitus.AllocationRevisionKey(spaceID, cmd.BillID, 1), dal4splitus.PostingIntentKey(spaceID, posting.OperationKey))
	})
	first, err := service.SaveBill(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	stored := new(models4splitus.Bill)
	if err = db.Get(ctx, record.NewRecordWithData(dal4splitus.BillKey(spaceID, cmd.BillID), stored)); err != nil {
		t.Fatal(err)
	}
	if source.chargeCalls != 1 || len(stored.ResolvedSourceEffects) != 1 {
		t.Fatalf("charge calls/effects = %d/%+v", source.chargeCalls, stored.ResolvedSourceEffects)
	}
	effect := stored.ResolvedSourceEffects[0]
	if effect.OwnerSpaceID != spaceID || effect.AgreementID != "agreement-1" || effect.EnrollmentID != "enrollment-1" || effect.ChargeID != "charge-2026-09" || effect.OccurrenceID != "month:2026-09" || effect.ExpectedMinor != expected || !effect.InvoiceReconciliationEligible || !effect.SourceAttributionCaptured {
		t.Fatalf("captured agreement effect = %+v", effect)
	}
	if len(effect.ContactAttributions) != 1 || effect.ContactAttributions[0].AmountMinor != expected || len(effect.AssetAttributions) != 1 || effect.AssetAttributions[0].ID != "home-1" {
		t.Fatalf("captured agreement attribution = %+v", effect)
	}
	source.charge.AmountMinor = ptrInt64(13000)
	replayed, err := service.SaveBill(ctx, cmd)
	if err != nil || replayed.InputDigest != first.InputDigest || source.chargeCalls != 1 {
		t.Fatalf("replay result/calls = %+v, %v, %d", replayed, err, source.chargeCalls)
	}
}

func TestPublicBillJourneyPreservesInitialAgreementPriceRevision(t *testing.T) {
	ctx, db := newTestDALgoDB(t)
	spaceID := fmt.Sprintf("agrpub%d", time.Now().UnixNano())
	actorID := "recorder-user"
	space := dbo4spaceus.NewSpaceEntry(coretypes.SpaceID(spaceID))
	space.Data.Type, space.Data.Status, space.Data.Title = coretypes.SpaceTypeGroup, dbmodels.StatusActive, "Housemates"
	space.Data.UserIDs, space.Data.Modules = []string{actorID}, []string{splitusCapability}
	space.Data.CreatedAt, space.Data.UpdatedAt = time.Now().UTC(), time.Now().UTC()
	space.Data.CreatedBy, space.Data.UpdatedBy, space.Data.Version = actorID, actorID, 1
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Insert(ctx, space.Record)
	}); err != nil {
		t.Fatal(err)
	}
	request := publicBillRequest()
	request.SpaceID = spaceID
	request.BillID = "bill-initial-agreement-price"
	request.RecorderUserID = actorID
	request.RecurringOccurrence.HappeningID = "electricity-plan"
	request.RecurringOccurrence.OccurrenceID = "month:2026-09"
	request.RecurringOccurrence.ChargeID = "charge-2026-09"
	expected := int64(12000)
	source := &agreementChargeSource{charge: validAgreementCharge(spaceID, expected)}
	source.charge.AcceptedPrice.PriceRevision = 0
	debtus := &canonicalPosterDebtusProvider{}
	service, err := NewService(db, exactAuthorizer{spaceID: spaceID, userID: actorID}, debtus, source)
	if err != nil {
		t.Fatal(err)
	}
	provider, err := NewBillProviderV1(service, testBillProviderAuthority{}, fixedActorContactResolver("contact-a"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { deleteSplitusTestSpace(t, db, spaceID) })
	authenticatedCtx := facade.NewContextWithUserID(ctx, actorID)

	created, err := provider.CreateBill(authenticatedCtx, actorID, request)
	if err != nil {
		t.Fatal(err)
	}
	if len(created.Bill.ResolvedSourceEffects) != 1 || created.Bill.ResolvedSourceEffects[0].PriceRevision != 0 || created.Bill.ResolvedSourceEffects[0].ChargeID != source.charge.ChargeID {
		t.Fatalf("created source effects = %+v", created.Bill.ResolvedSourceEffects)
	}
	got, err := provider.GetBill(authenticatedCtx, actorID, contract4splitus.GetBillV1Request{ContractVersion: contract4splitus.BillContractVersion, SpaceID: spaceID, BillID: request.BillID})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Bill.ResolvedSourceEffects) != 1 || got.Bill.ResolvedSourceEffects[0].PriceRevision != 0 || got.Bill.ResolvedSourceEffects[0].ChargeID != source.charge.ChargeID {
		t.Fatalf("read source effects = %+v", got.Bill.ResolvedSourceEffects)
	}
	listed, err := provider.ListBills(authenticatedCtx, actorID, contract4splitus.ListBillsV1Request{ContractVersion: contract4splitus.BillContractVersion, SpaceID: spaceID, PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(listed.Items) != 1 || listed.Items[0].BillID != request.BillID {
		t.Fatalf("listed bills = %+v", listed.Items)
	}
}

func TestSaveBillRejectsIncompatibleFinancialAgreementChargeWithoutWriting(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		mutate                  func(*calendariusmodels.FinancialAgreementChargeFact)
		ignoreRequestedChargeID bool
	}{
		{name: "income", mutate: func(f *calendariusmodels.FinancialAgreementChargeFact) {
			f.Direction = calendariusmodels.FinancialChargeDirectionIncome
		}},
		{name: "normalized comparison", mutate: func(f *calendariusmodels.FinancialAgreementChargeFact) {
			f.TemporalBasis = calendariusmodels.FinancialChargeBasisNormalized
			f.InvoiceReconciliationEligible = false
		}},
		{name: "wrong currency", mutate: func(f *calendariusmodels.FinancialAgreementChargeFact) {
			f.Currency, f.AcceptedPrice.Currency = "GBP", "GBP"
		}},
		{name: "wrong period", mutate: func(f *calendariusmodels.FinancialAgreementChargeFact) { f.EconomicPeriod.EndDate = "2026-10-31" }},
		{name: "wrong charge identity", mutate: func(f *calendariusmodels.FinancialAgreementChargeFact) { f.ChargeID = "different-charge" }, ignoreRequestedChargeID: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, db := newTestDALgoDB(t)
			spaceID := fmt.Sprintf("bad%d", time.Now().UnixNano())
			cmd := recurringSaveCommand(spaceID, "bill-bad-agreement", 12000)
			source := &agreementChargeSource{charge: validAgreementCharge(spaceID, 12000)}
			cmd.RecurringOccurrence.ChargeID = source.charge.ChargeID
			tc.mutate(&source.charge)
			source.ignoreRequestedChargeID = tc.ignoreRequestedChargeID
			service, err := NewService(db, exactAuthorizer{spaceID: spaceID, userID: cmd.RecorderUserID}, &lostReplyProvider{}, source)
			if err != nil {
				t.Fatal(err)
			}
			_, posting, err := buildRevision(cmd)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = service.SaveBill(ctx, cmd); !errors.Is(err, ErrConflict) {
				t.Fatalf("error = %v", err)
			}
			for _, key := range []*record.Key{dal4splitus.BillKey(spaceID, cmd.BillID), dal4splitus.AllocationRevisionKey(spaceID, cmd.BillID, 1), dal4splitus.PostingIntentKey(spaceID, posting.OperationKey)} {
				if getErr := db.Get(ctx, record.NewRecordWithData(key, new(map[string]any))); !record.IsNotFound(getErr) {
					t.Fatalf("key %v persisted after invalid charge: %v", key, getErr)
				}
			}
		})
	}
}

func validAgreementCharge(spaceID string, expected int64) calendariusmodels.FinancialAgreementChargeFact {
	scope := calendariusmodels.FinancialEnrollmentScope{Kind: "whole_happening", Subjects: []calendariusmodels.FinancialEnrollmentSubjectRef{}}
	return calendariusmodels.FinancialAgreementChargeFact{
		OwnerSpaceID: spaceID, ReportingSpaceID: spaceID, AgreementID: "agreement-1", EnrollmentID: "enrollment-1", EnrollmentScope: &scope,
		HappeningID: "electricity-plan", Title: "Electricity", Regular: true, AgreementRevision: 2, TermsRevision: 2,
		ChargeID: "charge-2026-09", OccurrenceID: "month:2026-09", Direction: calendariusmodels.FinancialChargeDirectionExpense,
		AmountMinor: &expected, Currency: "EUR", EconomicPeriod: calendariusmodels.FinancialChargePeriod{StartDate: "2026-09-01", EndDate: "2026-09-30"},
		TemporalBasis: calendariusmodels.FinancialChargeBasisContractPeriod, BillingTiming: calendariusmodels.FinancialChargeBillingUnknown,
		OwnerTimezone: "Europe/Dublin", InvoiceReconciliationEligible: true,
		AcceptedPrice:       calendariusmodels.AcceptedPriceTerms{PriceID: "monthly-price", PriceRevision: 4, AmountMinor: expected, Currency: "EUR", Quantity: 1, Term: calendariusmodels.FinancialCommitmentTerm{Unit: "month", Length: 1}},
		ContactAttributions: []calendariusmodels.FinancialAttribution{{ID: "child-1", AmountMinor: expected}}, AssetAttributions: []calendariusmodels.FinancialAttribution{{ID: "home-1", AmountMinor: expected}},
		Status: calendariusmodels.FinancialChargeStatusAvailable, Diagnostics: []string{},
	}
}

func ptrInt64(value int64) *int64 { return &value }

func TestSaveBillRejectsInvalidOrStaleFinancialOccurrenceWithoutWriting(t *testing.T) {
	tests := []struct {
		name      string
		candidate calendariusmodels.FinancialOccurrenceCandidate
		err       error
	}{
		{name: "missing", err: calendariusmodels.ErrFinancialOccurrenceNotFound},
		{name: "cross source", candidate: availableCandidate("other", "EUR", 12000)},
		{name: "stale currency", candidate: availableCandidate("electricity-plan", "GBP", 12000)},
		{name: "stale amount", candidate: availableCandidate("electricity-plan", "EUR", 12100)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, db := newTestDALgoDB(t)
			spaceID := fmt.Sprintf("inv%d", time.Now().UnixNano())
			cmd := recurringSaveCommand(spaceID, "bill-invalid", 12000)
			source := &mutableOccurrenceSource{candidate: tt.candidate, err: tt.err}
			service, err := NewService(db, exactAuthorizer{spaceID: spaceID, userID: cmd.RecorderUserID}, &lostReplyProvider{}, source)
			if err != nil {
				t.Fatal(err)
			}
			_, posting, err := buildRevision(cmd)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = service.SaveBill(ctx, cmd); err == nil {
				t.Fatal("invalid source accepted")
			}
			if tt.name == "missing" && !errors.Is(err, contract4splitus.ErrInvalidRequest) {
				t.Fatalf("missing source classification = %v", err)
			}
			if tt.name != "missing" && !errors.Is(err, ErrConflict) {
				t.Fatalf("stale source classification = %v", err)
			}
			for _, key := range []*record.Key{dal4splitus.BillKey(spaceID, cmd.BillID), dal4splitus.AllocationRevisionKey(spaceID, cmd.BillID, 1), dal4splitus.PostingIntentKey(spaceID, posting.OperationKey)} {
				if getErr := db.Get(ctx, record.NewRecordWithData(key, new(map[string]any))); !record.IsNotFound(getErr) {
					t.Fatalf("key %v persisted after invalid source: %v", key, getErr)
				}
			}
		})
	}
}

func TestSaveBillRejectsInvalidOccurrenceQueryBeforeCallingSourceOrWriting(t *testing.T) {
	ctx, db := newTestDALgoDB(t)
	spaceID := fmt.Sprintf("qry%d", time.Now().UnixNano())
	cmd := recurringSaveCommand(spaceID, "bill-invalid-query", 12000)
	cmd.Utility.Period.EndDate = "2027-01-01"
	source := &mutableOccurrenceSource{}
	service, err := NewService(db, exactAuthorizer{spaceID: spaceID, userID: cmd.RecorderUserID}, &lostReplyProvider{}, source)
	if err != nil {
		t.Fatal(err)
	}
	_, posting, err := buildRevision(cmd)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.SaveBill(ctx, cmd); !errors.Is(err, contract4splitus.ErrInvalidRequest) {
		t.Fatalf("invalid query classification = %v", err)
	}
	if source.calls != 0 {
		t.Fatalf("source called for invalid query %d times", source.calls)
	}
	for _, key := range []*record.Key{dal4splitus.BillKey(spaceID, cmd.BillID), dal4splitus.AllocationRevisionKey(spaceID, cmd.BillID, 1), dal4splitus.PostingIntentKey(spaceID, posting.OperationKey)} {
		if getErr := db.Get(ctx, record.NewRecordWithData(key, new(map[string]any))); !record.IsNotFound(getErr) {
			t.Fatalf("key %v persisted after invalid query: %v", key, getErr)
		}
	}
}

func TestSaveBillRejectsRecurringOccurrenceWithoutUtilityPeriodAsInvalidRequest(t *testing.T) {
	ctx, db := newTestDALgoDB(t)
	spaceID := fmt.Sprintf("nou%d", time.Now().UnixNano())
	cmd := recurringSaveCommand(spaceID, "bill-no-utility", 12000)
	cmd.Utility = nil
	source := &mutableOccurrenceSource{}
	service, err := NewService(db, exactAuthorizer{spaceID: spaceID, userID: cmd.RecorderUserID}, &lostReplyProvider{}, source)
	if err != nil {
		t.Fatal(err)
	}
	_, posting, err := buildRevision(cmd)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.SaveBill(ctx, cmd); !errors.Is(err, contract4splitus.ErrInvalidRequest) {
		t.Fatalf("missing utility period classification = %v", err)
	}
	if source.calls != 0 {
		t.Fatalf("source called despite missing utility period %d times", source.calls)
	}
	for _, key := range []*record.Key{dal4splitus.BillKey(spaceID, cmd.BillID), dal4splitus.AllocationRevisionKey(spaceID, cmd.BillID, 1), dal4splitus.PostingIntentKey(spaceID, posting.OperationKey)} {
		if getErr := db.Get(ctx, record.NewRecordWithData(key, new(map[string]any))); !record.IsNotFound(getErr) {
			t.Fatalf("key %v persisted after missing utility period: %v", key, getErr)
		}
	}
}

func availableCandidate(happeningID, currency string, expected int64) calendariusmodels.FinancialOccurrenceCandidate {
	return calendariusmodels.FinancialOccurrenceCandidate{HappeningID: happeningID, OccurrenceID: "month:2026-09", PriceID: "price-1", PriceRevision: 3, Currency: currency, ExpectedMinor: &expected, PricingAvailability: "available"}
}
