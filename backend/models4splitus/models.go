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

type Bill struct {
	SpaceID        string    `firestore:"spaceID"`
	BillID         string    `firestore:"billID"`
	Title          string    `firestore:"title,omitempty"`
	Currency       string    `firestore:"currency"`
	TotalMinor     int64     `firestore:"totalMinor"`
	LatestRevision int64     `firestore:"latestRevision"`
	LatestDigest   string    `firestore:"latestDigest"`
	RecorderUserID string    `firestore:"recorderUserID"`
	CreatedAt      time.Time `firestore:"createdAt"`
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
