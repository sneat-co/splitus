package app4splitus

import (
	"context"

	"github.com/sneat-co/splitus/backend/models4splitus"
)

// CompatibilityApplication is the sole application boundary behind retained
// Debtus-era HTTP aliases. Implementations adapt these transport-neutral
// requests to BotApplication commands; compatibility handlers never persist or
// settle records directly.
type CompatibilityApplication interface {
	CreateLegacyBill(context.Context, string, LegacyCreateBillRequest) (models4splitus.BotBillReadModel, error)
	ReadLegacyBill(context.Context, string, string) (models4splitus.BotBillReadModel, error)
	CreateLegacySplit(context.Context, string, LegacyCreateSplitRequest) (LegacyCreateSplitResponse, error)
	ReadLegacySplit(context.Context, string, string, string) (LegacySplitReadModel, error)
	ListLegacySplits(context.Context, string, string) ([]LegacySplitSummary, error)
}

type LegacyBillMember struct {
	UserID          string `json:"userID,omitempty"`
	ContactID       string `json:"contactID,omitempty"`
	Name            string `json:"name,omitempty"`
	AmountMinor     int64  `json:"amountMinor,omitempty"`
	PaidMinor       int64  `json:"paidMinor,omitempty"`
	AdjustmentMinor int64  `json:"adjustmentMinor,omitempty"`
	Share           int    `json:"share,omitempty"`
}

type LegacyCreateBillRequest struct {
	OperationID string
	SpaceID     string
	BillID      string
	Title       string
	Currency    string
	TotalMinor  int64
	SplitMode   models4splitus.BotSplitMode
	Members     []LegacyBillMember
}

type LegacySplitShare struct {
	ContactID string `json:"contactID,omitempty"`
	Amount    string `json:"amount,omitempty"`
	Percent   string `json:"percent,omitempty"`
}

type LegacyCreateSplitRequest struct {
	OperationID           string
	SpaceID               string                      `json:"spaceID"`
	BillID                string                      `json:"billID,omitempty"`
	Title                 string                      `json:"title,omitempty"`
	Currency              string                      `json:"currency"`
	Amount                string                      `json:"amount"`
	SplitMode             models4splitus.BotSplitMode `json:"splitMode,omitempty"`
	ParticipantContactIDs []string                    `json:"participantContactIDs"`
	Shares                []LegacySplitShare          `json:"shares,omitempty"`
}

type LegacySplitTransfer struct {
	ID          string `json:"id"`
	ContactID   string `json:"contactID"`
	AmountMinor int64  `json:"amount"`
}

type LegacyCreateSplitResponse struct {
	ID        string                `json:"id"`
	Transfers []LegacySplitTransfer `json:"transfers"`
}

type LegacySplitParticipant struct {
	ContactID  string `json:"contactID,omitempty"`
	UserID     string `json:"userID,omitempty"`
	Name       string `json:"name"`
	ShareMinor int64  `json:"share"`
	IsPayer    bool   `json:"isPayer,omitempty"`
	Status     string `json:"status"`
}

type LegacySplitReadModel struct {
	ID           string                   `json:"id"`
	Title        string                   `json:"title,omitempty"`
	Currency     string                   `json:"currency"`
	AmountMinor  int64                    `json:"amount"`
	Status       string                   `json:"status"`
	Participants []LegacySplitParticipant `json:"participants"`
}

type LegacySplitSummary struct {
	ID           string `json:"id"`
	Title        string `json:"title,omitempty"`
	AmountMinor  int64  `json:"amount"`
	Currency     string `json:"currency"`
	Status       string `json:"status"`
	MembersCount int    `json:"membersCount"`
}
