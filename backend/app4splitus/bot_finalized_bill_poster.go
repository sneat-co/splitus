package app4splitus

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/bits"

	"github.com/sneat-co/sneat-ext-contracts/debtus/contract4debtus"
	"github.com/sneat-co/sneat-ext-contracts/splitus/contract4splitus"
	"github.com/sneat-co/splitus/backend/models4splitus"
)

// BotMemberContactResolver converts a bot participant identity into the
// Contactus contact ID used by the canonical Splitus allocation contract.
type BotMemberContactResolver interface {
	ResolveBotMemberContactID(context.Context, string, models4splitus.BotBillMember) (string, error)
}

// BillProviderFinalizedBillPoster promotes a completed bot workflow into the
// same canonical bill aggregate used by Splitus.app. Bot workflow records stay
// immutable financial projections after this point; Debtus posting is owned by
// BillServiceV1.
type BillProviderFinalizedBillPoster struct {
	provider contract4splitus.BillServiceV1
	contacts BotMemberContactResolver
}

var _ FinalizedBillPoster = (*BillProviderFinalizedBillPoster)(nil)

func NewBillProviderFinalizedBillPoster(provider contract4splitus.BillServiceV1, contacts BotMemberContactResolver) (*BillProviderFinalizedBillPoster, error) {
	if provider == nil {
		return nil, errors.New("splitus bill provider is required")
	}
	if contacts == nil {
		return nil, errors.New("bot member Contactus resolver is required")
	}
	return &BillProviderFinalizedBillPoster{provider: provider, contacts: contacts}, nil
}

func (p *BillProviderFinalizedBillPoster) PostFinalizedBill(ctx context.Context, _ string, actorUserID string, bill models4splitus.BotBillReadModel) (BotPostingResult, error) {
	if err := validateStoredBotBill(bill); err != nil {
		return BotPostingResult{}, err
	}
	if bill.Status != models4splitus.BotBillStatusOutstanding {
		return BotPostingResult{}, ErrBotBillState
	}
	if actorUserID == "" {
		return BotPostingResult{}, ErrUnauthorized
	}
	paid, owed, err := p.allocations(ctx, bill)
	if err != nil {
		return BotPostingResult{}, err
	}
	var title *string
	if bill.Title != "" {
		value := bill.Title
		title = &value
	}
	request := contract4splitus.CreateBillV1Request{
		ContractVersion: contract4splitus.BillContractVersion,
		SpaceID:         bill.Ref.SpaceID,
		BillID:          bill.Ref.BillID,
		RecorderUserID:  actorUserID,
		Title:           title,
		BillKind:        contract4splitus.BillKindGeneral,
		Currency:        contract4splitus.CurrencyCode(bill.Currency),
		ActualAmount:    decimalMinor(bill.TotalMinor),
		PaidAllocations: paid,
		OwedAllocations: owed,
	}
	if err = request.Validate(); err != nil {
		return BotPostingResult{}, fmt.Errorf("convert bot bill to canonical Splitus bill: %w", err)
	}
	response, err := p.provider.CreateBill(ctx, actorUserID, request)
	if err != nil {
		return BotPostingResult{}, err
	}
	if err = response.Validate(); err != nil {
		return BotPostingResult{}, fmt.Errorf("canonical Splitus bill response: %w", err)
	}
	if response.Bill.SpaceID != bill.Ref.SpaceID || response.Bill.BillID != bill.Ref.BillID {
		return BotPostingResult{}, ErrConflict
	}
	result := BotPostingResult{
		Status:       contract4debtus.PostingStatus(response.Bill.Posting.Status),
		DebtusSource: contract4debtus.SourceRef{Namespace: contract4debtus.SourceNamespaceSplitus, SpaceID: bill.Ref.SpaceID, RecordID: bill.Ref.BillID},
	}
	if receipt := response.Bill.Posting.Receipt; receipt != nil {
		seen := make(map[string]bool)
		for _, line := range receipt.ObligationLines {
			for _, obligationID := range line.ObligationIDs {
				if !seen[obligationID] {
					result.DebtusBillIDs = append(result.DebtusBillIDs, obligationID)
					seen[obligationID] = true
				}
			}
		}
	}
	return result, nil
}

func (p *BillProviderFinalizedBillPoster) allocations(ctx context.Context, bill models4splitus.BotBillReadModel) ([]contract4splitus.BillAllocationV1, []contract4splitus.BillAllocationV1, error) {
	if len(bill.Members) < 2 || len(bill.Members) > contract4splitus.MaxBillParticipants {
		return nil, nil, errors.New("canonical Splitus bill requires 2 to 256 participants")
	}
	contactIDs := make([]string, len(bill.Members))
	seenContacts := make(map[string]bool, len(bill.Members))
	for i, member := range bill.Members {
		contactID, err := p.contacts.ResolveBotMemberContactID(ctx, bill.Ref.SpaceID, member)
		if err != nil {
			return nil, nil, fmt.Errorf("resolve participant %q: %w", member.MemberID, err)
		}
		if err = validateStorageID("resolved contactID", contactID); err != nil {
			return nil, nil, err
		}
		if seenContacts[contactID] {
			return nil, nil, errors.New("bot participants resolve to the same Contactus contact")
		}
		seenContacts[contactID] = true
		contactIDs[i] = contactID
	}
	owedMinor, err := botOwedAllocations(bill)
	if err != nil {
		return nil, nil, err
	}
	paid := make([]contract4splitus.BillAllocationV1, 0, len(bill.Members))
	owed := make([]contract4splitus.BillAllocationV1, 0, len(bill.Members))
	var paidTotal, owedTotal int64
	for i, member := range bill.Members {
		if member.PaidMinor > 0 {
			paid = append(paid, contract4splitus.BillAllocationV1{AllocationID: "bot-paid-" + opaqueDigest(member.MemberID), ContactID: contactIDs[i], Amount: decimalMinor(member.PaidMinor)})
			paidTotal, err = checkedAddInt64(paidTotal, member.PaidMinor)
			if err != nil {
				return nil, nil, err
			}
		}
		if owedMinor[i] > 0 {
			owed = append(owed, contract4splitus.BillAllocationV1{AllocationID: "bot-owed-" + opaqueDigest(member.MemberID), ContactID: contactIDs[i], Amount: decimalMinor(owedMinor[i])})
			owedTotal, err = checkedAddInt64(owedTotal, owedMinor[i])
			if err != nil {
				return nil, nil, err
			}
		}
	}
	if paidTotal != bill.TotalMinor || owedTotal != bill.TotalMinor {
		return nil, nil, errors.New("bot paid and owed allocations must each equal the bill total")
	}
	return paid, owed, nil
}

func botOwedAllocations(bill models4splitus.BotBillReadModel) ([]int64, error) {
	owed := make([]int64, len(bill.Members))
	if bill.SplitMode == models4splitus.BotSplitModeExactAmount {
		var total int64
		for i, member := range bill.Members {
			owed[i] = member.OwesMinor
			var err error
			total, err = checkedAddInt64(total, member.OwesMinor)
			if err != nil {
				return nil, err
			}
		}
		if total != bill.TotalMinor {
			return nil, errors.New("exact-amount participant owes do not equal the bill total")
		}
		return owed, nil
	}
	weights := make([]int64, len(bill.Members))
	if bill.SplitMode == models4splitus.BotSplitModeEqually {
		for i := range weights {
			weights[i] = 1
		}
	} else {
		var totalWeight int64
		for i, member := range bill.Members {
			weights[i] = int64(member.Shares)
			var err error
			totalWeight, err = checkedAddInt64(totalWeight, weights[i])
			if err != nil {
				return nil, err
			}
		}
		if totalWeight == 0 {
			for i := range weights {
				weights[i] = 10
			}
		}
	}
	var adjustmentTotal int64
	for _, member := range bill.Members {
		var err error
		adjustmentTotal, err = checkedAddInt64(adjustmentTotal, member.Adjustment)
		if err != nil {
			return nil, err
		}
	}
	adjustedTotal, err := checkedSubInt64(bill.TotalMinor, adjustmentTotal)
	if err != nil {
		return nil, err
	}
	if adjustedTotal < 0 {
		return nil, errors.New("participant adjustments exceed the bill total")
	}
	var totalWeight int64
	for _, weight := range weights {
		totalWeight, err = checkedAddInt64(totalWeight, weight)
		if err != nil {
			return nil, err
		}
	}
	if totalWeight <= 0 {
		return nil, errors.New("participant shares must have a positive total")
	}
	var allocated int64
	preferred := 0
	for i, member := range bill.Members {
		if member.UserID == bill.CreatorUserID {
			preferred = i
		}
		base, err := weightedMinorUnits(adjustedTotal, weights[i], totalWeight)
		if err != nil {
			return nil, err
		}
		owed[i], err = checkedAddInt64(base, member.Adjustment)
		if err != nil {
			return nil, err
		}
		if owed[i] < 0 {
			return nil, errors.New("participant adjustment produces a negative owed amount")
		}
		allocated, err = checkedAddInt64(allocated, owed[i])
		if err != nil {
			return nil, err
		}
	}
	remainder, err := checkedSubInt64(bill.TotalMinor, allocated)
	if err != nil {
		return nil, err
	}
	owed[preferred], err = checkedAddInt64(owed[preferred], remainder)
	if err != nil {
		return nil, err
	}
	if owed[preferred] < 0 {
		return nil, errors.New("rounding remainder produces a negative owed amount")
	}
	return owed, nil
}

func weightedMinorUnits(total, weight, totalWeight int64) (int64, error) {
	if total < 0 || weight < 0 || totalWeight <= 0 || weight > totalWeight {
		return 0, errors.New("invalid weighted Splitus allocation")
	}
	hi, lo := bits.Mul64(uint64(total), uint64(weight))
	quotient, _ := bits.Div64(hi, lo, uint64(totalWeight))
	if quotient > math.MaxInt64 {
		return 0, errors.New("weighted Splitus allocation overflows")
	}
	return int64(quotient), nil
}

func checkedAddInt64(a, b int64) (int64, error) {
	if b > 0 && a > math.MaxInt64-b || b < 0 && a < math.MinInt64-b {
		return 0, errors.New("splitus allocation sum overflows")
	}
	return a + b, nil
}

func checkedSubInt64(a, b int64) (int64, error) {
	if b > 0 && a < math.MinInt64+b || b < 0 && a > math.MaxInt64+b {
		return 0, errors.New("splitus allocation difference overflows")
	}
	return a - b, nil
}
