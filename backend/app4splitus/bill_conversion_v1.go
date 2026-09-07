package app4splitus

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/sneat-ext-contracts/debtus/contract4debtus"
	"github.com/sneat-co/sneat-ext-contracts/splitus/contract4splitus"
	"github.com/sneat-co/splitus/backend/dal4splitus"
	"github.com/sneat-co/splitus/backend/models4splitus"
)

func createCommand(request contract4splitus.CreateBillV1Request) (SaveBillCommand, error) {
	total, err := request.ActualAmount.MinorUnits()
	if err != nil {
		return SaveBillCommand{}, err
	}
	paid := make([]models4splitus.BillAllocation, len(request.PaidAllocations))
	owed := make([]models4splitus.BillAllocation, len(request.OwedAllocations))
	participants := make(map[string]*models4splitus.ParticipantAllocation)
	convert := func(input []contract4splitus.BillAllocationV1, output []models4splitus.BillAllocation, paidSide bool) error {
		for i, allocation := range input {
			minor, parseErr := allocation.Amount.MinorUnits()
			if parseErr != nil {
				return parseErr
			}
			output[i] = models4splitus.BillAllocation{AllocationID: allocation.AllocationID, ContactID: allocation.ContactID, AmountMinor: minor}
			participant := participants[allocation.ContactID]
			if participant == nil {
				participant = &models4splitus.ParticipantAllocation{ContactID: allocation.ContactID}
				participants[allocation.ContactID] = participant
			}
			if paidSide {
				participant.PaidMinor = minor
			} else {
				participant.OwesMinor = minor
			}
		}
		return nil
	}
	if err = convert(request.PaidAllocations, paid, true); err != nil {
		return SaveBillCommand{}, err
	}
	if err = convert(request.OwedAllocations, owed, false); err != nil {
		return SaveBillCommand{}, err
	}
	sort.Slice(paid, func(i, j int) bool { return paid[i].AllocationID < paid[j].AllocationID })
	sort.Slice(owed, func(i, j int) bool { return owed[i].AllocationID < owed[j].AllocationID })
	combined := make([]models4splitus.ParticipantAllocation, 0, len(participants))
	for _, participant := range participants {
		combined = append(combined, *participant)
	}
	title, titlePresent := "", request.Title != nil
	if titlePresent {
		title = *request.Title
	}
	command := SaveBillCommand{ContractVersion: request.ContractVersion, SpaceID: request.SpaceID, BillID: request.BillID, Title: title, TitlePresent: titlePresent, BillKind: string(request.BillKind), Currency: string(request.Currency), TotalMinor: total, RecorderUserID: request.RecorderUserID, Revision: 1, Participants: combined, PaidAllocations: paid, OwedAllocations: owed}
	if request.Utility != nil {
		provider := ""
		if request.Utility.ProviderName != nil {
			provider = *request.Utility.ProviderName
		}
		command.Utility = &models4splitus.UtilityDetails{UtilityKind: string(request.Utility.UtilityKind), ProviderName: provider, Period: models4splitus.BillingPeriod{StartDate: request.Utility.Period.StartDate, EndDate: request.Utility.Period.EndDate}}
	}
	if occurrence := request.RecurringOccurrence; occurrence != nil {
		stored := &models4splitus.RecurringOccurrence{HappeningID: occurrence.HappeningID, OccurrenceID: occurrence.OccurrenceID, ChargeID: occurrence.ChargeID, ExpectedComparison: string(occurrence.ExpectedComparison)}
		if occurrence.ExpectedAmount != nil {
			value, _ := occurrence.ExpectedAmount.MinorUnits()
			stored.ExpectedMinor = &value
		}
		if occurrence.StandingChargeAmount != nil {
			value, _ := occurrence.StandingChargeAmount.MinorUnits()
			stored.StandingChargeMinor = &value
		}
		if occurrence.PreviousComparable != nil {
			value, _ := occurrence.PreviousComparable.ActualAmount.MinorUnits()
			stored.PreviousComparable = &models4splitus.PreviousComparableBill{BillID: occurrence.PreviousComparable.BillID, ActualMinor: value, Comparison: string(occurrence.PreviousComparable.Comparison)}
		}
		command.RecurringOccurrence = stored
	}
	return command, nil
}

func (p *BillProviderV1) loadAggregateAndIntent(ctx context.Context, spaceID, billID, actorID string) (bill models4splitus.Bill, revision models4splitus.AllocationRevision, intent models4splitus.PostingIntent, err error) {
	digest := BillReadPayloadDigest(spaceID, billID)
	auth, err := p.authority.PrepareReadBills(ctx, p.service.db, spaceID, actorID, ActionReadBill, digest)
	if err != nil {
		return bill, revision, intent, fmt.Errorf("%w: %v", ErrUnauthorized, err)
	}
	err = p.service.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		if err := p.service.authorizer.AuthorizeBillMutation(ctx, tx, AuthorizationRequest{SpaceID: spaceID, ActorID: actorID, Action: ActionReadBill, PayloadDigest: digest, Authorization: auth}); err != nil {
			return fmt.Errorf("%w: %v", ErrUnauthorized, err)
		}
		billRecord := record.NewRecordWithData(dal4splitus.BillKey(spaceID, billID), &bill)
		if err := tx.Get(ctx, billRecord); err != nil {
			if record.IsNotFound(err) {
				return ErrNotFound
			}
			return err
		}
		if bill.SpaceID != spaceID || bill.BillID != billID || bill.LatestRevision <= 0 {
			return ErrConflict
		}
		revisionRecord := record.NewRecordWithData(dal4splitus.AllocationRevisionKey(spaceID, billID, uint64(bill.LatestRevision)), &revision)
		if err := tx.Get(ctx, revisionRecord); err != nil {
			return err
		}
		operationKey := bill.OperationKey
		if operationKey == "" {
			operationKey = "splitus-bill-" + opaqueDigest(spaceID, billID, fmt.Sprint(bill.LatestRevision))
		}
		intentRecord := record.NewRecordWithData(dal4splitus.PostingIntentKey(spaceID, operationKey), &intent)
		if err := tx.Get(ctx, intentRecord); err != nil {
			return err
		}
		if revision.SpaceID != spaceID || revision.BillID != billID || revision.Revision != bill.LatestRevision || revision.AllocationDigest != bill.LatestDigest || intent.SpaceID != spaceID || intent.BillID != billID || intent.Revision != bill.LatestRevision || intent.AllocationDigest != bill.LatestDigest {
			return ErrConflict
		}
		return nil
	})
	return
}

func (p *BillProviderV1) toBillV1(ctx context.Context, actorID string, bill models4splitus.Bill, revision models4splitus.AllocationRevision, intent models4splitus.PostingIntent) (contract4splitus.BillV1, error) {
	request, err := storedCreateRequest(bill, revision)
	if err != nil {
		return contract4splitus.BillV1{}, err
	}
	posting, err := storedPosting(intent)
	if err != nil {
		return contract4splitus.BillV1{}, err
	}
	createdAt, updatedAt := bill.CreatedAt, bill.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = intent.UpdatedAt
	}
	if updatedAt.Before(createdAt) {
		return contract4splitus.BillV1{}, ErrConflict
	}
	output := contract4splitus.BillV1{CreateBillV1Request: request, Revision: strconv.FormatInt(bill.LatestRevision, 10), Posting: posting, CreatedAt: createdAt.UTC().Format(time.RFC3339Nano), UpdatedAt: updatedAt.UTC().Format(time.RFC3339Nano)}
	output.ResolvedSourceEffects = make([]contract4splitus.ResolvedSourceEffectV1, len(bill.ResolvedSourceEffects))
	for i, effect := range bill.ResolvedSourceEffects {
		contacts := make([]contract4splitus.SourceContactLinkV1, len(effect.ContactLinks))
		for j, link := range effect.ContactLinks {
			contacts[j] = contract4splitus.SourceContactLinkV1{ContactID: link.ContactID, Roles: append([]string(nil), link.Roles...)}
		}
		output.ResolvedSourceEffects[i] = contract4splitus.ResolvedSourceEffectV1{
			PriceID: effect.PriceID, PriceRevision: effect.PriceRevision,
			ExpectedAmount: decimalMinor(effect.ExpectedMinor), SourceAttributionCaptured: effect.SourceAttributionCaptured,
			AssetIDs: append([]string(nil), effect.AssetIDs...), ContactLinks: contacts,
			OwnerSpaceID: effect.OwnerSpaceID, AgreementID: effect.AgreementID, EnrollmentID: effect.EnrollmentID, ChargeID: effect.ChargeID, OccurrenceID: effect.OccurrenceID,
			Direction: effect.Direction, TemporalBasis: effect.TemporalBasis, InvoiceReconciliationEligible: effect.InvoiceReconciliationEligible,
		}
		if effect.EconomicPeriod != nil {
			output.ResolvedSourceEffects[i].EconomicPeriod = &contract4splitus.BillingPeriodV1{StartDate: effect.EconomicPeriod.StartDate, EndDate: effect.EconomicPeriod.EndDate}
		}
		output.ResolvedSourceEffects[i].ContactAttributions = sourceAttributionsV1(effect.ContactAttributions)
		output.ResolvedSourceEffects[i].AssetAttributions = sourceAttributionsV1(effect.AssetAttributions)
	}
	if intent.Status == contract4debtus.PostingStatusApplied {
		status, statusErr := p.service.obligations.GetSourceObligationsStatus(ctx, contract4debtus.GetSourceObligationsStatusRequest{Source: contract4debtus.SourceRef{Namespace: contract4debtus.SourceNamespaceSplitus, SpaceID: bill.SpaceID, RecordID: bill.BillID}, ActorUserID: actorID})
		if statusErr != nil {
			return contract4splitus.BillV1{}, fmt.Errorf("read Debtus settlement: %w", statusErr)
		}
		debtus, convertErr := debtusStatusV1(bill, revision, intent, status)
		if convertErr != nil {
			return contract4splitus.BillV1{}, convertErr
		}
		output.Debtus = &debtus
	}
	return output, nil
}

func sourceAttributionsV1(values []models4splitus.ResolvedSourceAttribution) []contract4splitus.SourceAttributionV1 {
	result := make([]contract4splitus.SourceAttributionV1, len(values))
	for i, value := range values {
		result[i] = contract4splitus.SourceAttributionV1{ID: value.ID, Amount: decimalMinor(value.AmountMinor)}
	}
	return result
}

func storedCreateRequest(bill models4splitus.Bill, revision models4splitus.AllocationRevision) (contract4splitus.CreateBillV1Request, error) {
	if bill.SpaceID == "" || bill.BillID == "" || bill.TotalMinor <= 0 || bill.CreatedAt.IsZero() {
		return contract4splitus.CreateBillV1Request{}, ErrConflict
	}
	version := bill.ContractVersion
	if version == 0 {
		version = contract4splitus.BillContractVersion
	}
	kind := contract4splitus.BillKind(bill.BillKind)
	if kind == "" {
		kind = contract4splitus.BillKindGeneral
	}
	titlePresent := bill.TitlePresent || bill.Title != ""
	var title *string
	if titlePresent {
		value := bill.Title
		title = &value
	}
	paid, owed := bill.PaidAllocations, bill.OwedAllocations
	if len(paid) == 0 && len(owed) == 0 {
		for _, participant := range revision.Participants {
			if participant.PaidMinor > 0 {
				paid = append(paid, models4splitus.BillAllocation{AllocationID: "paid-" + opaqueDigest(participant.ContactID), ContactID: participant.ContactID, AmountMinor: participant.PaidMinor})
			}
			if participant.OwesMinor > 0 {
				owed = append(owed, models4splitus.BillAllocation{AllocationID: "owed-" + opaqueDigest(participant.ContactID), ContactID: participant.ContactID, AmountMinor: participant.OwesMinor})
			}
		}
	}
	request := contract4splitus.CreateBillV1Request{ContractVersion: version, SpaceID: bill.SpaceID, BillID: bill.BillID, RecorderUserID: bill.RecorderUserID, Title: title, BillKind: kind, Currency: contract4splitus.CurrencyCode(bill.Currency), ActualAmount: decimalMinor(bill.TotalMinor), PaidAllocations: publicAllocations(paid), OwedAllocations: publicAllocations(owed)}
	if bill.Utility != nil {
		var provider *string
		if bill.Utility.ProviderName != "" {
			value := bill.Utility.ProviderName
			provider = &value
		}
		request.Utility = &contract4splitus.UtilityDetailsV1{UtilityKind: contract4splitus.UtilityKind(bill.Utility.UtilityKind), ProviderName: provider, Period: contract4splitus.BillingPeriodV1{StartDate: bill.Utility.Period.StartDate, EndDate: bill.Utility.Period.EndDate}}
	}
	if occurrence := bill.RecurringOccurrence; occurrence != nil {
		public := &contract4splitus.RecurringOccurrenceV1{HappeningID: occurrence.HappeningID, OccurrenceID: occurrence.OccurrenceID, ChargeID: occurrence.ChargeID, ExpectedComparison: contract4splitus.ExpectedActualComparison(occurrence.ExpectedComparison)}
		if occurrence.ExpectedMinor != nil {
			value := decimalMinor(*occurrence.ExpectedMinor)
			public.ExpectedAmount = &value
		}
		if occurrence.StandingChargeMinor != nil {
			value := decimalMinor(*occurrence.StandingChargeMinor)
			public.StandingChargeAmount = &value
		}
		if occurrence.PreviousComparable != nil {
			public.PreviousComparable = &contract4splitus.PreviousComparableBillV1{BillID: occurrence.PreviousComparable.BillID, ActualAmount: decimalMinor(occurrence.PreviousComparable.ActualMinor), Comparison: contract4splitus.ExpectedActualComparison(occurrence.PreviousComparable.Comparison)}
		}
		request.RecurringOccurrence = public
	}
	if err := request.Validate(); err != nil {
		return contract4splitus.CreateBillV1Request{}, fmt.Errorf("invalid stored Splitus bill: %w", err)
	}
	return request, nil
}

func publicAllocations(stored []models4splitus.BillAllocation) []contract4splitus.BillAllocationV1 {
	result := make([]contract4splitus.BillAllocationV1, len(stored))
	for i, allocation := range stored {
		result[i] = contract4splitus.BillAllocationV1{AllocationID: allocation.AllocationID, ContactID: allocation.ContactID, Amount: decimalMinor(allocation.AmountMinor)}
	}
	return result
}

func storedPosting(intent models4splitus.PostingIntent) (contract4splitus.BillPostingV1, error) {
	posting := contract4splitus.BillPostingV1{Status: contract4splitus.PostingStatus(intent.Status), OperationKey: intent.OperationKey, InputDigest: intent.InputDigest}
	if intent.Status == contract4debtus.PostingStatusAttention {
		code := attentionCode(intent.AttentionReason)
		posting.AttentionCode = &code
	}
	if intent.Status == contract4debtus.PostingStatusApplied {
		if intent.AppliedReceipt == nil {
			return contract4splitus.BillPostingV1{}, ErrConflict
		}
		lines := make([]contract4splitus.DebtusReceiptLineV1, len(intent.AppliedReceipt.Obligations))
		for i, line := range intent.AppliedReceipt.Obligations {
			lines[i] = contract4splitus.DebtusReceiptLineV1{LineID: line.LineID, ObligationIDs: append([]string(nil), line.ObligationIDs...)}
		}
		posting.Receipt = &contract4splitus.BillPostingReceiptV1{ReceiptID: intent.AppliedReceipt.ReceiptID, OperationKey: intent.AppliedReceipt.OperationKey, InputDigest: intent.AppliedReceipt.InputDigest, Revision: strconv.FormatInt(intent.AppliedReceipt.Revision, 10), ObligationLines: lines}
	}
	if err := posting.Validate(strconv.FormatInt(intent.Revision, 10)); err != nil {
		return contract4splitus.BillPostingV1{}, fmt.Errorf("invalid stored posting: %w", err)
	}
	return posting, nil
}

func attentionCode(reason string) contract4splitus.BillAttentionCode {
	switch {
	case containsAny(reason, "authoriz", "permission", "membership"):
		return contract4splitus.BillAttentionAuthorizationChanged
	case containsAny(reason, "revision", "operation", "digest", "source"):
		return contract4splitus.BillAttentionSourceConflict
	case containsAny(reason, "receipt", "proof", "mapping"):
		return contract4splitus.BillAttentionInvalidReceipt
	case reason != "":
		return contract4splitus.BillAttentionProviderRejected
	default:
		return contract4splitus.BillAttentionOperatorAction
	}
}

func containsAny(value string, needles ...string) bool {
	for _, needle := range needles {
		if len(needle) > 0 && stringContainsFold(value, needle) {
			return true
		}
	}
	return false
}
func stringContainsFold(value, needle string) bool {
	for i := 0; i+len(needle) <= len(value); i++ {
		if equalFoldASCII(value[i:i+len(needle)], needle) {
			return true
		}
	}
	return false
}
func equalFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		if x >= 'A' && x <= 'Z' {
			x += 'a' - 'A'
		}
		if y >= 'A' && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}

func debtusStatusV1(bill models4splitus.Bill, revision models4splitus.AllocationRevision, intent models4splitus.PostingIntent, status contract4debtus.SourceObligationsStatus) (contract4splitus.DebtusStatusV1, error) {
	if intent.AppliedReceipt == nil || !sameReceipt(intent.AppliedReceipt, &status.LatestReceipt) || status.PostingStatus != contract4debtus.PostingStatusApplied {
		return contract4splitus.DebtusStatusV1{}, errors.New("provider status does not match the applied Splitus receipt")
	}
	if len(status.Obligations) != len(intent.AppliedReceipt.Obligations) {
		return contract4splitus.DebtusStatusV1{}, errors.New("provider status omits or adds an applied obligation line")
	}
	desired := make(map[string]contract4debtus.ObligationLine, len(revision.DesiredLines))
	for _, line := range revision.DesiredLines {
		desired[line.LineID] = line
	}
	receiptIDs := make(map[string][]string, len(intent.AppliedReceipt.Obligations))
	for _, line := range intent.AppliedReceipt.Obligations {
		receiptIDs[line.LineID] = line.ObligationIDs
	}
	obligations := make([]contract4splitus.DebtusObligationV1, len(status.Obligations))
	settled, unsettled := 0, 0
	for i, source := range status.Obligations {
		line, exists := desired[source.LineID]
		if !exists || line.Debtor != source.Debtor || line.Creditor != source.Creditor || line.Currency != source.Currency || line.AmountMinor != source.PrincipalMinor || !sameStringsAsSet(receiptIDs[source.LineID], source.ObligationIDs) {
			return contract4splitus.DebtusStatusV1{}, errors.New("financial provider status does not match the accepted Splitus allocation")
		}
		mapped := contract4splitus.DebtusSettlementStatus(source.Status)
		switch mapped {
		case contract4splitus.DebtusSettlementStatusSettled:
			settled++
		case contract4splitus.DebtusSettlementStatusUnsettled:
			unsettled++
		}
		lineID := source.LineID
		obligations[i] = contract4splitus.DebtusObligationV1{LineID: source.LineID, ObligationIDs: append([]string(nil), source.ObligationIDs...), DebtorContactID: source.Debtor.ContactID, CreditorContactID: source.Creditor.ContactID, Currency: contract4splitus.CurrencyCode(source.Currency), PrincipalAmount: decimalMinor(source.PrincipalMinor), OutstandingAmount: decimalMinor(source.OutstandingMinor), RepaidAmount: decimalMinor(source.RepaidMinor), CreditAmount: decimalMinor(source.CreditMinor), Status: mapped, SettlementTarget: settlementTarget(bill.SpaceID, bill.BillID, &lineID)}
	}
	overall := contract4splitus.DebtusSettlementStatusPartSettled
	if len(obligations) == 0 || settled == len(obligations) {
		overall = contract4splitus.DebtusSettlementStatusSettled
	} else if unsettled == len(obligations) {
		overall = contract4splitus.DebtusSettlementStatusUnsettled
	}
	result := contract4splitus.DebtusStatusV1{Status: overall, Obligations: obligations, SettlementTarget: settlementTarget(bill.SpaceID, bill.BillID, nil)}
	if err := result.Validate(bill.SpaceID, bill.BillID, contract4splitus.CurrencyCode(bill.Currency)); err != nil {
		return contract4splitus.DebtusStatusV1{}, fmt.Errorf("invalid Debtus status: %w", err)
	}
	return result, nil
}

func settlementTarget(spaceID, billID string, lineID *string) contract4splitus.DebtusSettlementTargetV1 {
	return contract4splitus.DebtusSettlementTargetV1{Route: contract4splitus.SettlementRoute, SpaceID: spaceID, SourceNamespace: contract4splitus.DebtusSourceNamespace, SourceRecordID: billID, LineID: lineID}
}
func sameStringsAsSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := map[string]struct{}{}
	for _, value := range a {
		if _, ok := seen[value]; ok {
			return false
		}
		seen[value] = struct{}{}
	}
	for _, value := range b {
		if _, ok := seen[value]; !ok {
			return false
		}
	}
	return true
}

func (p *BillProviderV1) toListItem(ctx context.Context, actorID, actorContactID string, bill models4splitus.Bill, revision models4splitus.AllocationRevision, intent models4splitus.PostingIntent) (contract4splitus.BillListItemV1, error) {
	if bill.CreatedAt.IsZero() || bill.SpaceID == "" || bill.BillID == "" {
		return contract4splitus.BillListItemV1{}, ErrConflict
	}
	request, err := storedCreateRequest(bill, revision)
	if err != nil {
		return contract4splitus.BillListItemV1{}, err
	}
	item := contract4splitus.BillListItemV1{ContractVersion: contract4splitus.BillContractVersion, SpaceID: bill.SpaceID, BillID: bill.BillID, Title: request.Title, BillKind: request.BillKind, Currency: request.Currency, ActualAmount: request.ActualAmount, OwnPaidAmount: decimalMinor(publicAllocationForContact(request.PaidAllocations, actorContactID)), OwnOwedAmount: decimalMinor(publicAllocationForContact(request.OwedAllocations, actorContactID)), PostingStatus: contract4splitus.PostingStatus(intent.Status), CreatedAt: bill.CreatedAt.UTC().Format(time.RFC3339Nano)}
	if request.Utility != nil {
		utilityKind := request.Utility.UtilityKind
		period := request.Utility.Period
		item.UtilityKind, item.Period = &utilityKind, &period
	}
	if item.PostingStatus == contract4splitus.PostingStatusApplied {
		status, err := p.service.obligations.GetSourceObligationsStatus(ctx, contract4debtus.GetSourceObligationsStatusRequest{Source: contract4debtus.SourceRef{Namespace: contract4debtus.SourceNamespaceSplitus, SpaceID: bill.SpaceID, RecordID: bill.BillID}, ActorUserID: actorID})
		if err != nil {
			return contract4splitus.BillListItemV1{}, fmt.Errorf("read Debtus settlement for bill %s: %w", bill.BillID, err)
		}
		debtus, err := debtusStatusV1(bill, revision, intent, status)
		if err != nil {
			return contract4splitus.BillListItemV1{}, err
		}
		item.DebtusSettlementStatus = &debtus.Status
	}
	if err := item.Validate(); err != nil {
		return contract4splitus.BillListItemV1{}, fmt.Errorf("invalid stored bill list item: %w", err)
	}
	return item, nil
}

func publicAllocationForContact(allocations []contract4splitus.BillAllocationV1, contactID string) int64 {
	for _, allocation := range allocations {
		if allocation.ContactID == contactID {
			minor, _ := allocation.Amount.MinorUnits()
			return minor
		}
	}
	return 0
}

func decimalMinor(value int64) contract4splitus.ExactDecimalString {
	return contract4splitus.ExactDecimalString(fmt.Sprintf("%d.%02d", value/100, value%100))
}
