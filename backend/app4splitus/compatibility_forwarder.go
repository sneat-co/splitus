package app4splitus

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/sneat-co/splitus/backend/models4splitus"
)

type LegacySplitProjection interface {
	PostedTransfers(context.Context, string, models4splitus.BotBillReadModel) ([]LegacySplitTransfer, error)
	ProjectSplit(context.Context, string, models4splitus.BotBillReadModel) (LegacySplitReadModel, error)
}

type LegacySplitMemberResolver interface {
	ResolveLegacySplitMembers(context.Context, string, string, []string) (string, map[string]string, error)
}

// CompatibilityForwarder translates retained wire shapes into the same
// BotApplication used by current bot delivery. It contains no persistence or
// financial implementation of its own.
type CompatibilityForwarder struct {
	bots       BotApplication
	projection LegacySplitProjection
	members    LegacySplitMemberResolver
}

func NewCompatibilityForwarder(bots BotApplication, projection LegacySplitProjection, members LegacySplitMemberResolver) (*CompatibilityForwarder, error) {
	if bots == nil || projection == nil || members == nil {
		return nil, errors.New("splitus bot application, legacy split projection, and member resolver are required")
	}
	return &CompatibilityForwarder{bots: bots, projection: projection, members: members}, nil
}

var _ CompatibilityApplication = (*CompatibilityForwarder)(nil)

func (f *CompatibilityForwarder) CreateLegacyBill(ctx context.Context, actorUserID string, request LegacyCreateBillRequest) (models4splitus.BotBillReadModel, error) {
	if request.OperationID == "" {
		return models4splitus.BotBillReadModel{}, errors.New("idempotency key is required")
	}
	if request.BillID == "" {
		request.BillID = "legacy-" + opaqueDigest(request.OperationID)
	}
	mode := request.SplitMode
	if mode == "" {
		mode = models4splitus.BotSplitModeEqually
	}
	actor := models4splitus.BotBillMember{MemberID: actorUserID, UserID: actorUserID}
	members := make([]models4splitus.BotBillMember, 0, len(request.Members))
	for i, member := range request.Members {
		converted, err := legacyMember(member, i)
		if err != nil {
			return models4splitus.BotBillReadModel{}, err
		}
		if member.UserID == actorUserID {
			actor = converted
			actor.MemberID, actor.UserID = actorUserID, actorUserID
			continue
		}
		members = append(members, converted)
	}
	bill, err := f.bots.CreateDraft(ctx, CreateDraftCommand{
		OperationID: compatibilityOperationID(request.OperationID, "draft"), SpaceID: request.SpaceID, BillID: request.BillID,
		ActorUserID: actorUserID, Title: request.Title, Currency: request.Currency, TotalMinor: request.TotalMinor,
		ActorPaidMinor: actor.PaidMinor, ActorOwesMinor: actor.OwesMinor, ActorShares: actor.Shares, ActorAdjustment: actor.Adjustment,
	})
	if err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	if len(members) > 0 {
		bill, err = f.bots.AddParticipants(ctx, AddParticipantsCommand{OperationID: compatibilityOperationID(request.OperationID, "participants"), Ref: bill.Ref, ActorUserID: actorUserID, ExpectedRevision: bill.Revision, Members: members})
		if err != nil {
			return models4splitus.BotBillReadModel{}, err
		}
	}
	return f.bots.ChangeSplitMode(ctx, ChangeSplitModeCommand{OperationID: compatibilityOperationID(request.OperationID, "mode"), Ref: bill.Ref, ActorUserID: actorUserID, ExpectedRevision: bill.Revision, Mode: mode})
}

func (f *CompatibilityForwarder) ReadLegacyBill(ctx context.Context, actorUserID, billID string) (models4splitus.BotBillReadModel, error) {
	ref, err := f.bots.ResolveLegacyBill(ctx, actorUserID, billID)
	if err != nil {
		return models4splitus.BotBillReadModel{}, err
	}
	return f.bots.ReadBill(ctx, actorUserID, ref)
}

func (f *CompatibilityForwarder) CreateLegacySplit(ctx context.Context, actorUserID string, request LegacyCreateSplitRequest) (LegacyCreateSplitResponse, error) {
	totalMinor, err := parseLegacyDecimalMinor(request.Amount)
	if err != nil {
		return LegacyCreateSplitResponse{}, err
	}
	if request.OperationID == "" {
		return LegacyCreateSplitResponse{}, errors.New("idempotency key is required")
	}
	mode := request.SplitMode
	if mode == "" {
		mode = models4splitus.BotSplitModeEqually
	}
	members, err := legacySplitMembers(actorUserID, totalMinor, mode, request.ParticipantContactIDs, request.Shares)
	if err != nil {
		return LegacyCreateSplitResponse{}, err
	}
	actorName, contactNames, err := f.members.ResolveLegacySplitMembers(ctx, actorUserID, request.SpaceID, request.ParticipantContactIDs)
	if err != nil {
		return LegacyCreateSplitResponse{}, err
	}
	for i := range members {
		if members[i].UserID == actorUserID {
			members[i].Name = actorName
		} else {
			members[i].Name = contactNames[members[i].ContactID]
		}
	}
	bill, err := f.CreateLegacyBill(ctx, actorUserID, LegacyCreateBillRequest{
		OperationID: compatibilityOperationID(request.OperationID, "create"), SpaceID: request.SpaceID, BillID: request.BillID, Title: request.Title,
		Currency: request.Currency, TotalMinor: totalMinor, SplitMode: mode, Members: members,
	})
	if err != nil {
		return LegacyCreateSplitResponse{}, err
	}
	bill, err = f.bots.FinalizeBill(ctx, FinalizeBillCommand{OperationID: compatibilityOperationID(request.OperationID, "finalize"), Ref: bill.Ref, ActorUserID: actorUserID, ExpectedRevision: bill.Revision})
	if err != nil {
		return LegacyCreateSplitResponse{}, err
	}
	bill, err = f.bots.PostFinalizedBill(ctx, PostFinalizedBillCommand{OperationID: compatibilityOperationID(request.OperationID, "post"), Ref: bill.Ref, ActorUserID: actorUserID, ExpectedRevision: bill.Revision})
	if err != nil {
		return LegacyCreateSplitResponse{}, err
	}
	transfers, err := f.projection.PostedTransfers(ctx, actorUserID, bill)
	if err != nil {
		return LegacyCreateSplitResponse{}, err
	}
	return LegacyCreateSplitResponse{ID: bill.Ref.BillID, Transfers: transfers}, nil
}

func (f *CompatibilityForwarder) ReadLegacySplit(ctx context.Context, actorUserID, spaceID, billID string) (LegacySplitReadModel, error) {
	bill, err := f.bots.ReadBill(ctx, actorUserID, models4splitus.BillRef{SpaceID: spaceID, BillID: billID})
	if err != nil {
		return LegacySplitReadModel{}, err
	}
	return f.projection.ProjectSplit(ctx, actorUserID, bill)
}

func (f *CompatibilityForwarder) ListLegacySplits(ctx context.Context, actorUserID, spaceID string) ([]LegacySplitSummary, error) {
	bills, err := f.bots.ListBillsForSpace(ctx, actorUserID, spaceID)
	if err != nil {
		return nil, err
	}
	result := make([]LegacySplitSummary, len(bills))
	for i, bill := range bills {
		result[i] = LegacySplitSummary{ID: bill.Ref.BillID, Title: bill.Title, AmountMinor: bill.TotalMinor, Currency: bill.Currency, Status: string(bill.Status)}
		full, readErr := f.bots.ReadBill(ctx, actorUserID, bill.Ref)
		if readErr != nil {
			return nil, readErr
		}
		result[i].MembersCount = len(full.Members)
	}
	return result, nil
}

func legacyMember(member LegacyBillMember, index int) (models4splitus.BotBillMember, error) {
	id := member.UserID
	if id == "" {
		id = member.ContactID
	}
	if id == "" {
		return models4splitus.BotBillMember{}, fmt.Errorf("legacy member %d requires userID or contactID", index)
	}
	return models4splitus.BotBillMember{MemberID: id, UserID: member.UserID, ContactID: member.ContactID, Name: member.Name, Shares: member.Share, PaidMinor: member.PaidMinor, OwesMinor: member.AmountMinor, Adjustment: member.AdjustmentMinor}, nil
}

func legacySplitMembers(actorUserID string, totalMinor int64, mode models4splitus.BotSplitMode, contactIDs []string, shares []LegacySplitShare) ([]LegacyBillMember, error) {
	if len(contactIDs) == 0 {
		return nil, errors.New("legacy split requires at least one participant contact")
	}
	members := make([]LegacyBillMember, len(contactIDs)+1)
	members[0] = LegacyBillMember{UserID: actorUserID, AmountMinor: 0}
	for i, contactID := range contactIDs {
		if contactID == "" {
			return nil, fmt.Errorf("participant contact %d is empty", i)
		}
		members[i+1] = LegacyBillMember{ContactID: contactID}
	}
	switch mode {
	case models4splitus.BotSplitModeEqually:
		base := totalMinor / int64(len(members))
		remainder := totalMinor % int64(len(members))
		for i := range members {
			members[i].AmountMinor = base
			if int64(i) < remainder {
				members[i].AmountMinor++
			}
		}
	case models4splitus.BotSplitModeExactAmount:
		matched, err := matchLegacyShares(contactIDs, shares)
		if err != nil {
			return nil, err
		}
		var sum int64
		for i := range members {
			amount, parseErr := parseLegacyDecimalMinor(matched[members[i].ContactID].Amount)
			if parseErr != nil || amount < 0 {
				return nil, fmt.Errorf("invalid exact share for %q", members[i].ContactID)
			}
			members[i].AmountMinor = amount
			var ok bool
			if sum, ok = checkedAdd(sum, amount); !ok {
				return nil, errors.New("legacy exact shares overflow")
			}
		}
		if sum != totalMinor {
			return nil, errors.New("legacy exact shares do not reconcile to the total")
		}
	case models4splitus.BotSplitModePercentage:
		matched, err := matchLegacyShares(contactIDs, shares)
		if err != nil {
			return nil, err
		}
		var percentTotal, allocated int64
		type remainder struct {
			index int
			value int64
		}
		remainders := make([]remainder, 0, len(members))
		for i := range members {
			percent, parseErr := parseLegacyDecimalMinor(matched[members[i].ContactID].Percent)
			if parseErr != nil || percent < 0 {
				return nil, fmt.Errorf("invalid percentage share for %q", members[i].ContactID)
			}
			var ok bool
			if percentTotal, ok = checkedAdd(percentTotal, percent); !ok || percent > 0 && totalMinor > math.MaxInt64/percent {
				return nil, errors.New("legacy percentage shares overflow")
			}
			product := totalMinor * percent
			members[i].AmountMinor = product / 10000
			remainders = append(remainders, remainder{index: i, value: product % 10000})
			allocated += members[i].AmountMinor
		}
		if percentTotal != 10000 {
			return nil, errors.New("legacy percentage shares must total 100.00")
		}
		sort.SliceStable(remainders, func(i, j int) bool { return remainders[i].value > remainders[j].value })
		for i := 0; allocated < totalMinor; i++ {
			members[remainders[i].index].AmountMinor++
			allocated++
		}
	case models4splitus.BotSplitModeShares:
		return nil, errors.New("legacy create-split did not define weighted-share wire semantics")
	default:
		return nil, errors.New("unknown legacy split mode")
	}
	members[0].PaidMinor = totalMinor
	return members, nil
}

func compatibilityOperationID(root, stage string) string {
	return "legacy-" + opaqueDigest(root, stage)
}

func matchLegacyShares(contactIDs []string, shares []LegacySplitShare) (map[string]LegacySplitShare, error) {
	if len(shares) != len(contactIDs)+1 {
		return nil, errors.New("legacy custom shares require one payer and one entry per participant")
	}
	expected := map[string]bool{"": true}
	for _, id := range contactIDs {
		expected[id] = true
	}
	result := make(map[string]LegacySplitShare, len(shares))
	for _, share := range shares {
		if !expected[share.ContactID] {
			return nil, fmt.Errorf("share references unknown contact %q", share.ContactID)
		}
		if _, exists := result[share.ContactID]; exists {
			return nil, fmt.Errorf("duplicate share for contact %q", share.ContactID)
		}
		result[share.ContactID] = share
	}
	return result, nil
}

func parseLegacyDecimalMinor(value string) (int64, error) {
	value = strings.TrimSpace(value)
	parts := strings.Split(value, ".")
	if value == "" || len(parts) > 2 || parts[0] == "" {
		return 0, errors.New("amount must be an exact decimal with at most two fraction digits")
	}
	fraction := ""
	if len(parts) == 2 {
		fraction = parts[1]
	}
	if len(fraction) > 2 {
		return 0, errors.New("amount must have at most two fraction digits")
	}
	fraction += strings.Repeat("0", 2-len(fraction))
	major, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || major < 0 {
		return 0, errors.New("amount must be non-negative")
	}
	minor, err := strconv.ParseInt(fraction, 10, 64)
	if err != nil || major > (1<<63-1-minor)/100 {
		return 0, errors.New("amount is outside the supported range")
	}
	return major*100 + minor, nil
}
