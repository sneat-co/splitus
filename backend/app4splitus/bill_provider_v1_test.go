package app4splitus

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sneat-co/sneat-ext-contracts/debtus/contract4debtus"
	"github.com/sneat-co/sneat-ext-contracts/splitus/contract4splitus"
	"github.com/sneat-co/sneat-go-core/facade"
	"github.com/sneat-co/splitus/backend/models4splitus"
)

func TestPublicBillProviderBindsRecorderBeforePorts(t *testing.T) {
	provider := new(BillProviderV1)
	request := publicBillRequest()
	ctx := facade.NewContextWithUserID(context.Background(), "other-user")
	if _, err := provider.CreateBill(ctx, "other-user", request); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("recorder mismatch error = %v", err)
	}
}

func TestPublicBillReadsRejectInvalidCoreSpaceBeforePorts(t *testing.T) {
	provider := new(BillProviderV1)
	spaceID := strings.Repeat("s", 31)
	ctx := facade.NewContextWithUserID(context.Background(), "user-1")
	if _, err := provider.GetBill(ctx, "user-1", contract4splitus.GetBillV1Request{ContractVersion: 1, SpaceID: spaceID, BillID: "bill-1"}); !errors.Is(err, contract4splitus.ErrInvalidRequest) {
		t.Fatalf("get invalid Space error = %v", err)
	}
	if _, err := provider.ListBills(ctx, "user-1", contract4splitus.ListBillsV1Request{ContractVersion: 1, SpaceID: spaceID, PageSize: 1}); !errors.Is(err, contract4splitus.ErrInvalidRequest) {
		t.Fatalf("list invalid Space error = %v", err)
	}
}

func publicBillRequest() contract4splitus.CreateBillV1Request {
	title, provider := "September electricity", "Grid Co"
	expected := contract4splitus.ExactDecimalString("120.00")
	return contract4splitus.CreateBillV1Request{ContractVersion: contract4splitus.BillContractVersion, SpaceID: "space_1", BillID: "bill-2026-09", RecorderUserID: "user-1", Title: &title, BillKind: contract4splitus.BillKindUtility, Currency: contract4splitus.CurrencyEUR, ActualAmount: "125.34", PaidAllocations: []contract4splitus.BillAllocationV1{{AllocationID: "paid-b", ContactID: "contact-b", Amount: "25.34"}, {AllocationID: "paid-a", ContactID: "contact-a", Amount: "100.00"}}, OwedAllocations: []contract4splitus.BillAllocationV1{{AllocationID: "owed-a", ContactID: "contact-a", Amount: "62.67"}, {AllocationID: "owed-b", ContactID: "contact-b", Amount: "62.67"}}, Utility: &contract4splitus.UtilityDetailsV1{UtilityKind: contract4splitus.UtilityKindElectricity, ProviderName: &provider, Period: contract4splitus.BillingPeriodV1{StartDate: "2026-09-01", EndDate: "2026-09-30"}}, RecurringOccurrence: &contract4splitus.RecurringOccurrenceV1{HappeningID: "happening-1", OccurrenceID: "occurrence-2026-09", ChargeID: "charge-agreement-1-2026-09", ExpectedAmount: &expected, ExpectedComparison: contract4splitus.ExpectedActualIncreased}}
}

func TestCreateCommandPreservesExactPublicBillAndCanonicalizesAllocationOrder(t *testing.T) {
	request := publicBillRequest()
	command, err := createCommand(request)
	if err != nil {
		t.Fatal(err)
	}
	if command.TotalMinor != 12534 || command.PaidAllocations[0].AllocationID != "paid-a" {
		t.Fatalf("unexpected command: %+v", command)
	}
	first, _, err := buildRevision(command)
	if err != nil {
		t.Fatal(err)
	}
	request.PaidAllocations[0], request.PaidAllocations[1] = request.PaidAllocations[1], request.PaidAllocations[0]
	command2, err := createCommand(request)
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := buildRevision(command2)
	if err != nil {
		t.Fatal(err)
	}
	if first.AllocationDigest != second.AllocationDigest {
		t.Fatal("wire allocation order changed idempotency digest")
	}
	command2.RecurringOccurrence.ChargeID = "charge-agreement-2-2026-09"
	third, _, err := buildRevision(command2)
	if err != nil {
		t.Fatal(err)
	}
	if first.AllocationDigest == third.AllocationDigest {
		t.Fatal("selected charge identity did not change idempotency digest")
	}
}

func TestNormalizeExpectedComparisonForOmittedClientValue(t *testing.T) {
	request := publicBillRequest()
	explicit := request
	occurrence := *request.RecurringOccurrence
	request.RecurringOccurrence = &occurrence
	request.RecurringOccurrence.ExpectedComparison = ""
	normalizeExpectedComparison(&request)
	if request.RecurringOccurrence.ExpectedComparison != contract4splitus.ExpectedActualIncreased {
		t.Fatalf("comparison = %q", request.RecurringOccurrence.ExpectedComparison)
	}
	command, err := createCommand(request)
	if err != nil {
		t.Fatal(err)
	}
	if command.RecurringOccurrence.ExpectedComparison != string(contract4splitus.ExpectedActualIncreased) {
		t.Fatalf("stored comparison = %q", command.RecurringOccurrence.ExpectedComparison)
	}
	explicitCommand, err := createCommand(explicit)
	if err != nil {
		t.Fatal(err)
	}
	omittedRevision, _, err := buildRevision(command)
	if err != nil {
		t.Fatal(err)
	}
	explicitRevision, _, err := buildRevision(explicitCommand)
	if err != nil {
		t.Fatal(err)
	}
	if omittedRevision.AllocationDigest != explicitRevision.AllocationDigest {
		t.Fatal("omitted and matching legacy comparisons produced different replay digests")
	}
}

func TestStoredCreateRequestRoundTripsPublicFields(t *testing.T) {
	request := publicBillRequest()
	command, err := createCommand(request)
	if err != nil {
		t.Fatal(err)
	}
	revision, postingRequest, err := buildRevision(command)
	if err != nil {
		t.Fatal(err)
	}
	bill := models4splitus.Bill{ContractVersion: command.ContractVersion, SpaceID: command.SpaceID, BillID: command.BillID, Title: command.Title, TitlePresent: command.TitlePresent, BillKind: command.BillKind, Currency: command.Currency, TotalMinor: command.TotalMinor, PaidAllocations: command.PaidAllocations, OwedAllocations: command.OwedAllocations, Utility: command.Utility, RecurringOccurrence: command.RecurringOccurrence, LatestRevision: 1, LatestDigest: revision.AllocationDigest, OperationKey: postingRequest.OperationKey, RecorderUserID: command.RecorderUserID, CreatedAt: time.Now().UTC()}
	got, err := storedCreateRequest(bill, revision)
	if err != nil {
		t.Fatal(err)
	}
	if got.ActualAmount != request.ActualAmount || got.Utility == nil || got.Utility.Period != request.Utility.Period || got.RecurringOccurrence == nil || got.RecurringOccurrence.OccurrenceID != request.RecurringOccurrence.OccurrenceID || got.RecurringOccurrence.ChargeID != request.RecurringOccurrence.ChargeID {
		t.Fatalf("round trip lost fields: %+v", got)
	}
	if len(got.PaidAllocations) != 2 || got.PaidAllocations[0].AllocationID != "paid-a" {
		t.Fatalf("allocations=%+v", got.PaidAllocations)
	}
}

func TestBillCursorRejectsScopeAndContentTampering(t *testing.T) {
	utility := contract4splitus.UtilityKindElectricity
	request := contract4splitus.ListBillsV1Request{ContractVersion: 1, SpaceID: "space_1", PageSize: 10, UtilityKind: &utility}
	cursor := encodeBillCursor(request, "bill-10")
	request.Cursor = &cursor
	if got, err := decodeBillCursor(request); err != nil || got != "bill-10" {
		t.Fatalf("decode=%q err=%v", got, err)
	}
	other := request
	other.SpaceID = "space_2"
	if _, err := decodeBillCursor(other); err == nil {
		t.Fatal("cross-Space cursor accepted")
	}
	tampered := cursor[:len(cursor)-1] + "A"
	request.Cursor = &tampered
	if _, err := decodeBillCursor(request); err == nil {
		t.Fatal("tampered cursor accepted")
	}
}

func TestBillListFilterIsExactAndLegacySafe(t *testing.T) {
	electricity := contract4splitus.UtilityKindElectricity
	period := contract4splitus.BillingPeriodV1{StartDate: "2026-09-01", EndDate: "2026-09-30"}
	request := contract4splitus.ListBillsV1Request{UtilityKind: &electricity, Period: &period}
	bill := models4splitus.Bill{BillKind: string(contract4splitus.BillKindUtility), Utility: &models4splitus.UtilityDetails{UtilityKind: string(electricity), Period: models4splitus.BillingPeriod{StartDate: period.StartDate, EndDate: period.EndDate}}}
	if !matchesBillListFilter(bill, request) {
		t.Fatal("matching utility period was filtered out")
	}
	bill.Utility.Period.EndDate = "2026-10-01"
	if matchesBillListFilter(bill, request) {
		t.Fatal("different period matched")
	}
	if matchesBillListFilter(models4splitus.Bill{}, request) {
		t.Fatal("legacy general bill matched utility filter")
	}
}

func TestDebtusStatusMustMatchReceiptAndAcceptedAllocation(t *testing.T) {
	bill := models4splitus.Bill{SpaceID: "space_1", BillID: "bill-1", Currency: "EUR"}
	line := contract4debtus.ObligationLine{LineID: "line-1", Debtor: contract4debtus.ContactRef{SpaceID: "space_1", ContactID: "debtor"}, Creditor: contract4debtus.ContactRef{SpaceID: "space_1", ContactID: "creditor"}, Currency: "EUR", AmountMinor: 500}
	revision := models4splitus.AllocationRevision{DesiredLines: []contract4debtus.ObligationLine{line}}
	receipt := &models4splitus.AppliedReceipt{ReceiptID: "receipt-1", SourceNamespace: "splitus", SpaceID: "space_1", BillID: "bill-1", Revision: 1, OperationKey: "operation-1", InputDigest: "digest", Obligations: []contract4debtus.ObligationResult{{LineID: "line-1", ObligationIDs: []string{"obligation-1"}}}}
	intent := models4splitus.PostingIntent{AppliedReceipt: receipt}
	status := contract4debtus.SourceObligationsStatus{PostingStatus: contract4debtus.PostingStatusApplied, LatestReceipt: contract4debtus.SourceObligationsReceipt{ReceiptID: receipt.ReceiptID, Source: contract4debtus.SourceRef{Namespace: "splitus", SpaceID: "space_1", RecordID: "bill-1"}, Revision: 1, OperationKey: receipt.OperationKey, InputDigest: receipt.InputDigest, Obligations: []contract4debtus.ObligationResult{{LineID: "line-1", ObligationIDs: []string{"obligation-1"}}}}, Obligations: []contract4debtus.SourceObligationStatus{{LineID: "line-1", ObligationIDs: []string{"obligation-1"}, Debtor: line.Debtor, Creditor: line.Creditor, Currency: "EUR", PrincipalMinor: 500, OutstandingMinor: 500, Status: contract4debtus.SettlementStatusUnsettled}}}
	got, err := debtusStatusV1(bill, revision, intent, status)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != contract4splitus.DebtusSettlementStatusUnsettled || got.Obligations[0].SettlementTarget.LineID == nil {
		t.Fatalf("status=%+v", got)
	}
	omitted := status
	omitted.Obligations = nil
	if _, err := debtusStatusV1(bill, revision, intent, omitted); err == nil {
		t.Fatal("Debtus status omitted a receipt line")
	}
	status.Obligations[0].PrincipalMinor++
	if _, err := debtusStatusV1(bill, revision, intent, status); err == nil {
		t.Fatal("tampered Debtus principal accepted")
	}
}
