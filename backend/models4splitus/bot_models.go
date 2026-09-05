package models4splitus

import (
	"time"

	"github.com/sneat-co/sneat-ext-contracts/debtus/contract4debtus"
)

// BillRef is the stable public identity used by bot callbacks and old HTTP
// aliases. SpaceID is required for new callbacks. Legacy callbacks can resolve
// their bill-only identity through app4splitus.LegacyBillLocator.
type BillRef struct {
	SpaceID string `json:"spaceID" firestore:"spaceID"`
	BillID  string `json:"billID" firestore:"billID"`
}

type BotBillStatus string

const (
	BotBillStatusDraft       BotBillStatus = "draft"
	BotBillStatusOutstanding BotBillStatus = "outstanding"
	BotBillStatusSettled     BotBillStatus = "settled"
	BotBillStatusDeleted     BotBillStatus = "deleted"
)

type BotSplitMode string

const (
	BotSplitModeEqually     BotSplitMode = "equally"
	BotSplitModeExactAmount BotSplitMode = "exact-amount"
	BotSplitModePercentage  BotSplitMode = "percentage"
	BotSplitModeShares      BotSplitMode = "shares"
)

type BotBillMember struct {
	MemberID   string `json:"memberID" firestore:"memberID"`
	UserID     string `json:"userID,omitempty" firestore:"userID,omitempty"`
	ContactID  string `json:"contactID,omitempty" firestore:"contactID,omitempty"`
	Name       string `json:"name,omitempty" firestore:"name,omitempty"`
	Shares     int    `json:"shares,omitempty" firestore:"shares,omitempty"`
	PaidMinor  int64  `json:"paidMinor,omitempty" firestore:"paidMinor,omitempty"`
	OwesMinor  int64  `json:"owesMinor,omitempty" firestore:"owesMinor,omitempty"`
	Adjustment int64  `json:"adjustmentMinor,omitempty" firestore:"adjustmentMinor,omitempty"`
}

type BotBillReadModel struct {
	Ref                BillRef                       `json:"ref" firestore:"ref"`
	Revision           int64                         `json:"revision" firestore:"revision"`
	Status             BotBillStatus                 `json:"status" firestore:"status"`
	PreviousStatus     BotBillStatus                 `json:"previousStatus,omitempty" firestore:"previousStatus,omitempty"`
	SplitMode          BotSplitMode                  `json:"splitMode" firestore:"splitMode"`
	Title              string                        `json:"title,omitempty" firestore:"title,omitempty"`
	Currency           string                        `json:"currency,omitempty" firestore:"currency,omitempty"`
	TotalMinor         int64                         `json:"totalMinor" firestore:"totalMinor"`
	CreatorUserID      string                        `json:"creatorUserID" firestore:"creatorUserID"`
	RecorderUserID     string                        `json:"recorderUserID,omitempty" firestore:"recorderUserID,omitempty"`
	Members            []BotBillMember               `json:"members" firestore:"members"`
	GroupID            string                        `json:"groupID,omitempty" firestore:"groupID,omitempty"`
	DueDate            string                        `json:"dueDate,omitempty" firestore:"dueDate,omitempty"`
	Comments           []string                      `json:"comments,omitempty" firestore:"comments,omitempty"`
	TelegramMessageIDs []string                      `json:"telegramMessageIDs,omitempty" firestore:"telegramMessageIDs,omitempty"`
	TelegramInlineIDs  []string                      `json:"telegramInlineIDs,omitempty" firestore:"telegramInlineIDs,omitempty"`
	PostingStatus      contract4debtus.PostingStatus `json:"postingStatus,omitempty" firestore:"postingStatus,omitempty"`
	DebtusSource       *contract4debtus.SourceRef    `json:"debtusSource,omitempty" firestore:"debtusSource,omitempty"`
	DebtusBillIDs      []string                      `json:"debtusBillIDs,omitempty" firestore:"debtusBillIDs,omitempty"`
	ReturnChain        []string                      `json:"returnChain,omitempty" firestore:"returnChain,omitempty"`
	CreatedAt          time.Time                     `json:"createdAt" firestore:"createdAt"`
	UpdatedAt          time.Time                     `json:"updatedAt" firestore:"updatedAt"`
	DeletedAt          *time.Time                    `json:"deletedAt,omitempty" firestore:"deletedAt,omitempty"`
}

type BotBillSummary struct {
	Ref        BillRef       `json:"ref" firestore:"ref"`
	Title      string        `json:"title,omitempty" firestore:"title,omitempty"`
	Currency   string        `json:"currency" firestore:"currency"`
	TotalMinor int64         `json:"totalMinor" firestore:"totalMinor"`
	Status     BotBillStatus `json:"status" firestore:"status"`
}

type BotSpaceSummary struct {
	SpaceID         string           `json:"spaceID" firestore:"spaceID"`
	Title           string           `json:"title,omitempty" firestore:"title,omitempty"`
	PrimaryCurrency string           `json:"primaryCurrency,omitempty" firestore:"primaryCurrency,omitempty"`
	SplitMode       BotSplitMode     `json:"splitMode,omitempty" firestore:"splitMode,omitempty"`
	Members         []BotBillMember  `json:"members,omitempty" firestore:"members,omitempty"`
	Outstanding     []BotBillSummary `json:"outstanding,omitempty" firestore:"outstanding,omitempty"`
}

type BotUserSummary struct {
	UserID      string           `json:"userID" firestore:"userID"`
	Outstanding []BotBillSummary `json:"outstanding,omitempty" firestore:"outstanding,omitempty"`
	Balances    map[string]int64 `json:"balancesMinor,omitempty" firestore:"balancesMinor,omitempty"`
}

type BotGroupReadModel struct {
	Space BotSpaceSummary `json:"space" firestore:"space"`
	Chat  BotChatBinding  `json:"chat" firestore:"chat"`
}

type BotSettlementReadModel struct {
	SettlementID string                     `json:"settlementID" firestore:"settlementID"`
	SpaceID      string                     `json:"spaceID" firestore:"spaceID"`
	FromMemberID string                     `json:"fromMemberID" firestore:"fromMemberID"`
	ToMemberID   string                     `json:"toMemberID" firestore:"toMemberID"`
	Currency     string                     `json:"currency" firestore:"currency"`
	AmountMinor  int64                      `json:"amountMinor" firestore:"amountMinor"`
	BillIDs      []string                   `json:"billIDs,omitempty" firestore:"billIDs,omitempty"`
	DebtusRef    *contract4debtus.SourceRef `json:"debtusRef,omitempty" firestore:"debtusRef,omitempty"`
	CreatedAt    time.Time                  `json:"createdAt" firestore:"createdAt"`
}

type BotInlineDraft struct {
	OperationID string `json:"operationID"`
	SpaceID     string `json:"spaceID,omitempty"`
	ActorUserID string `json:"actorUserID"`
	Title       string `json:"title"`
	Currency    string `json:"currency"`
	TotalMinor  int64  `json:"totalMinor"`
	InlineID    string `json:"inlineID"`
}

type BotChatBinding struct {
	SpaceID    string `json:"spaceID" firestore:"spaceID"`
	ChatID     int64  `json:"chatID" firestore:"chatID"`
	Title      string `json:"title,omitempty" firestore:"title,omitempty"`
	InviteLink string `json:"inviteLink,omitempty" firestore:"inviteLink,omitempty"`
}
