package models4splitus

import (
	"time"

	"github.com/sneat-co/sneat-ext-contracts/debtus/contract4debtus"
)

const (
	BillsCollection               = "bills"
	AllocationRevisionsCollection = "allocationRevisions"
	PostingIntentsCollection      = "postingIntents"
	BillEditorGrantsCollection    = "billEditorGrants"
)

type BillEditorGrant struct {
	SpaceID         string     `firestore:"spaceID"`
	UserID          string     `firestore:"userID"`
	Revision        int64      `firestore:"revision"`
	GrantedByUserID string     `firestore:"grantedByUserID"`
	IssuedAt        time.Time  `firestore:"issuedAt"`
	ExpiresAt       time.Time  `firestore:"expiresAt,omitempty"`
	RevokedAt       *time.Time `firestore:"revokedAt,omitempty"`
}

type ParticipantAllocation struct {
	ContactID string `firestore:"contactID"`
	PaidMinor int64  `firestore:"paidMinor"`
	OwesMinor int64  `firestore:"owesMinor"`
}

// BillAllocation preserves the caller-stable allocation identity while all
// arithmetic remains in exact integer minor units.
type BillAllocation struct {
	AllocationID string `firestore:"allocationID"`
	ContactID    string `firestore:"contactID"`
	AmountMinor  int64  `firestore:"amountMinor"`
}

type BillingPeriod struct {
	StartDate string `firestore:"startDate"`
	EndDate   string `firestore:"endDate"`
}

type UtilityDetails struct {
	UtilityKind  string        `firestore:"utilityKind"`
	ProviderName string        `firestore:"providerName,omitempty"`
	Period       BillingPeriod `firestore:"period"`
}

type PreviousComparableBill struct {
	BillID      string `firestore:"billID"`
	ActualMinor int64  `firestore:"actualMinor"`
	Comparison  string `firestore:"comparison"`
}

type RecurringOccurrence struct {
	HappeningID         string                  `firestore:"happeningID"`
	OccurrenceID        string                  `firestore:"occurrenceID"`
	ChargeID            string                  `firestore:"chargeID,omitempty"`
	ExpectedMinor       *int64                  `firestore:"expectedMinor,omitempty"`
	StandingChargeMinor *int64                  `firestore:"standingChargeMinor,omitempty"`
	ExpectedComparison  string                  `firestore:"expectedComparison"`
	PreviousComparable  *PreviousComparableBill `firestore:"previousComparable,omitempty"`
}

type ResolvedSourceEffect struct {
	PriceID                       string                      `firestore:"priceID"`
	PriceRevision                 int64                       `firestore:"priceRevision"`
	ExpectedMinor                 int64                       `firestore:"expectedMinor"`
	SourceAttributionCaptured     bool                        `firestore:"sourceAttributionCaptured,omitempty"`
	AssetIDs                      []string                    `firestore:"assetIDs,omitempty"`
	ContactLinks                  []ResolvedSourceContactLink `firestore:"contactLinks,omitempty"`
	OwnerSpaceID                  string                      `firestore:"ownerSpaceID,omitempty"`
	AgreementID                   string                      `firestore:"agreementID,omitempty"`
	EnrollmentID                  string                      `firestore:"enrollmentID,omitempty"`
	ChargeID                      string                      `firestore:"chargeID,omitempty"`
	OccurrenceID                  string                      `firestore:"occurrenceID,omitempty"`
	Direction                     string                      `firestore:"direction,omitempty"`
	TemporalBasis                 string                      `firestore:"temporalBasis,omitempty"`
	EconomicPeriod                *BillingPeriod              `firestore:"economicPeriod,omitempty"`
	InvoiceReconciliationEligible bool                        `firestore:"invoiceReconciliationEligible,omitempty"`
	ContactAttributions           []ResolvedSourceAttribution `firestore:"contactAttributions,omitempty"`
	AssetAttributions             []ResolvedSourceAttribution `firestore:"assetAttributions,omitempty"`
}

type ResolvedSourceAttribution struct {
	ID          string `firestore:"id"`
	AmountMinor int64  `firestore:"amountMinor"`
}

// ResolvedSourceContactLink is immutable source attribution captured from the
// Calendarius owner at bill acceptance. It never defines who paid or owes.
type ResolvedSourceContactLink struct {
	ContactID string   `firestore:"contactID"`
	Roles     []string `firestore:"roles,omitempty"`
}

type Bill struct {
	ContractVersion       int                           `firestore:"contractVersion,omitempty"`
	SpaceID               string                        `firestore:"spaceID"`
	BillID                string                        `firestore:"billID"`
	Title                 string                        `firestore:"title,omitempty"`
	TitlePresent          bool                          `firestore:"titlePresent,omitempty"`
	BillKind              string                        `firestore:"billKind,omitempty"`
	Currency              string                        `firestore:"currency"`
	TotalMinor            int64                         `firestore:"totalMinor"`
	PaidAllocations       []BillAllocation              `firestore:"paidAllocations,omitempty"`
	OwedAllocations       []BillAllocation              `firestore:"owedAllocations,omitempty"`
	Utility               *UtilityDetails               `firestore:"utility,omitempty"`
	RecurringOccurrence   *RecurringOccurrence          `firestore:"recurringOccurrence,omitempty"`
	ResolvedSourceEffects []ResolvedSourceEffect        `firestore:"resolvedSourceEffects,omitempty"`
	LatestRevision        int64                         `firestore:"latestRevision"`
	LatestDigest          string                        `firestore:"latestDigest"`
	OperationKey          string                        `firestore:"operationKey,omitempty"`
	PostingStatus         contract4debtus.PostingStatus `firestore:"postingStatus,omitempty"`
	AttentionReason       string                        `firestore:"attentionReason,omitempty"`
	RecorderUserID        string                        `firestore:"recorderUserID"`
	CreatedAt             time.Time                     `firestore:"createdAt"`
	UpdatedAt             time.Time                     `firestore:"updatedAt,omitempty"`
}

type AllocationRevision struct {
	SpaceID          string                           `firestore:"spaceID"`
	BillID           string                           `firestore:"billID"`
	Revision         int64                            `firestore:"revision"`
	RecorderUserID   string                           `firestore:"recorderUserID"`
	Currency         string                           `firestore:"currency"`
	TotalMinor       int64                            `firestore:"totalMinor"`
	Participants     []ParticipantAllocation          `firestore:"participants"`
	DesiredLines     []contract4debtus.ObligationLine `firestore:"desiredLines"`
	AllocationDigest string                           `firestore:"allocationDigest"`
	CreatedAt        time.Time                        `firestore:"createdAt"`
}

type PostingIntent struct {
	SpaceID                  string                           `firestore:"spaceID"`
	BillID                   string                           `firestore:"billID"`
	Revision                 int64                            `firestore:"revision"`
	OperationKey             string                           `firestore:"operationKey"`
	InputDigest              string                           `firestore:"inputDigest"`
	AllocationDigest         string                           `firestore:"allocationDigest"`
	RecorderUserID           string                           `firestore:"recorderUserID"`
	AuthorityMode            string                           `firestore:"authorityMode"`
	EditorGrantRevision      int64                            `firestore:"editorGrantRevision,omitempty"`
	Status                   contract4debtus.PostingStatus    `firestore:"status"`
	SourceNamespace          string                           `firestore:"sourceNamespace"`
	ExpectedPreviousRevision int64                            `firestore:"expectedPreviousRevision"`
	DesiredLines             []contract4debtus.ObligationLine `firestore:"desiredLines"`
	AppliedReceipt           *AppliedReceipt                  `firestore:"appliedReceipt,omitempty"`
	AttentionReason          string                           `firestore:"attentionReason,omitempty"`
	CreatedAt                time.Time                        `firestore:"createdAt"`
	UpdatedAt                time.Time                        `firestore:"updatedAt"`
}

type AppliedReceipt struct {
	ReceiptID       string                             `firestore:"receiptID"`
	SourceNamespace string                             `firestore:"sourceNamespace"`
	SpaceID         string                             `firestore:"spaceID"`
	BillID          string                             `firestore:"billID"`
	Revision        int64                              `firestore:"revision"`
	OperationKey    string                             `firestore:"operationKey"`
	InputDigest     string                             `firestore:"inputDigest"`
	Obligations     []contract4debtus.ObligationResult `firestore:"obligations,omitempty"`
}
