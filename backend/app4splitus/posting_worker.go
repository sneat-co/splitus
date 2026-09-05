package app4splitus

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/sneat-ext-contracts/debtus/contract4debtus"
	"github.com/sneat-co/sneat-go-core/coretypes"
	"github.com/sneat-co/splitus/backend/dal4splitus"
	"github.com/sneat-co/splitus/backend/models4splitus"
)

func (s *Service) PostBill(ctx context.Context, spaceID, operationKey, recorderUserID string, auth Authorization) (models4splitus.PostingIntent, error) {
	if err := validatePostBillIDs(spaceID, operationKey, recorderUserID); err != nil {
		return models4splitus.PostingIntent{}, err
	}
	lease, err := s.gate.Enter(ctx, WriterSplitus, "bill.post")
	if err != nil {
		return models4splitus.PostingIntent{}, err
	}
	defer releaseLease(ctx, lease)
	intent, err := s.loadAndMarkPosting(ctx, spaceID, operationKey, recorderUserID, auth)
	if err != nil || intent.Status == contract4debtus.PostingStatusApplied || intent.Status == contract4debtus.PostingStatusAttention {
		return intent, err
	}
	request, err := requestFromIntent(intent)
	if err != nil {
		return intent, err
	}
	result, providerErr := s.obligations.ReconcileSourceObligations(ctx, request)
	if providerErr != nil {
		if isActionRequired(providerErr) {
			return s.persistPostingResult(ctx, intent, recorderUserID, auth, contract4debtus.ReconcileSourceObligationsResult{PostingStatus: contract4debtus.PostingStatusAttention, AttentionReason: providerErr.Error()})
		}
		return intent, providerErr // posting remains retryable with the exact request
	}
	if err = validatePostingResult(request, result); err != nil {
		return s.persistPostingResult(ctx, intent, recorderUserID, auth, contract4debtus.ReconcileSourceObligationsResult{PostingStatus: contract4debtus.PostingStatusAttention, AttentionReason: "Debtus returned structurally invalid posting proof: " + err.Error()})
	}
	return s.persistPostingResult(ctx, intent, recorderUserID, auth, result)
}

func validatePostBillIDs(spaceID, operationKey, recorderUserID string) error {
	if err := coretypes.ValidateSpaceID(coretypes.SpaceID(spaceID)); err != nil {
		return err
	}
	if err := validateStorageID("spaceID", spaceID); err != nil {
		return err
	}
	if err := validateOpaqueID("operationKey", operationKey); err != nil {
		return err
	}
	return validateStorageID("recorderUserID", recorderUserID)
}

func (s *Service) loadAndMarkPosting(ctx context.Context, spaceID, operationKey, recorderUserID string, auth Authorization) (intent models4splitus.PostingIntent, err error) {
	err = s.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		r := record.NewRecordWithData(dal4splitus.PostingIntentKey(spaceID, operationKey), &models4splitus.PostingIntent{})
		if err := tx.Get(ctx, r); err != nil {
			return err
		}
		intent = *r.Data().(*models4splitus.PostingIntent)
		if err := s.authorizer.AuthorizeBillMutation(ctx, tx, AuthorizationRequest{SpaceID: spaceID, ActorID: recorderUserID, Action: ActionPostBill, PayloadDigest: intent.InputDigest, Authorization: auth}); err != nil {
			return fmt.Errorf("%w: %v", ErrUnauthorized, err)
		}
		if intent.SpaceID != spaceID || intent.OperationKey != operationKey || intent.RecorderUserID != recorderUserID {
			return ErrConflict
		}
		billRecord := record.NewRecordWithData(dal4splitus.BillKey(spaceID, intent.BillID), &models4splitus.Bill{})
		if err := tx.Get(ctx, billRecord); err != nil {
			return err
		}
		bill := *billRecord.Data().(*models4splitus.Bill)
		if bill.SpaceID != spaceID || bill.BillID != intent.BillID || bill.LatestRevision != intent.Revision || bill.LatestDigest != intent.AllocationDigest || bill.OperationKey != "" && bill.OperationKey != operationKey {
			return ErrConflict
		}
		if intent.Status == contract4debtus.PostingStatusPending {
			intent.Status = contract4debtus.PostingStatusPosting
			intent.UpdatedAt = s.now().UTC()
			bill.OperationKey = operationKey
			bill.PostingStatus = contract4debtus.PostingStatusPosting
			bill.AttentionReason = ""
			bill.UpdatedAt = intent.UpdatedAt
			return tx.SetMulti(ctx, []record.Record{record.NewRecordWithData(r.Key(), &intent), record.NewRecordWithData(billRecord.Key(), &bill)})
		}
		return nil
	})
	return
}

func (s *Service) persistPostingResult(ctx context.Context, expected models4splitus.PostingIntent, recorderUserID string, auth Authorization, result contract4debtus.ReconcileSourceObligationsResult) (intent models4splitus.PostingIntent, err error) {
	err = s.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		if err := s.authorizer.AuthorizeBillMutation(ctx, tx, AuthorizationRequest{SpaceID: expected.SpaceID, ActorID: recorderUserID, Action: ActionPostBill, PayloadDigest: expected.InputDigest, Authorization: auth}); err != nil {
			return fmt.Errorf("%w: %v", ErrUnauthorized, err)
		}
		r := record.NewRecordWithData(dal4splitus.PostingIntentKey(expected.SpaceID, expected.OperationKey), &models4splitus.PostingIntent{})
		if err := tx.Get(ctx, r); err != nil {
			return err
		}
		intent = *r.Data().(*models4splitus.PostingIntent)
		if intent.InputDigest != expected.InputDigest || intent.Revision != expected.Revision || intent.RecorderUserID != recorderUserID {
			return ErrConflict
		}
		billRecord := record.NewRecordWithData(dal4splitus.BillKey(expected.SpaceID, expected.BillID), &models4splitus.Bill{})
		if err := tx.Get(ctx, billRecord); err != nil {
			return err
		}
		bill := *billRecord.Data().(*models4splitus.Bill)
		if bill.SpaceID != expected.SpaceID || bill.BillID != expected.BillID || bill.LatestRevision != expected.Revision || bill.LatestDigest != expected.AllocationDigest || bill.OperationKey != "" && bill.OperationKey != expected.OperationKey {
			return ErrConflict
		}
		if intent.Status == contract4debtus.PostingStatusApplied {
			if result.PostingStatus != contract4debtus.PostingStatusApplied || !sameReceipt(intent.AppliedReceipt, result.AppliedReceipt) {
				return ErrConflict
			}
			return nil
		}
		intent.Status, intent.AttentionReason, intent.UpdatedAt = result.PostingStatus, result.AttentionReason, s.now().UTC()
		if result.PostingStatus == contract4debtus.PostingStatusApplied {
			intent.AppliedReceipt = receiptToStored(*result.AppliedReceipt)
		}
		bill.OperationKey = expected.OperationKey
		bill.PostingStatus = result.PostingStatus
		bill.AttentionReason = result.AttentionReason
		bill.UpdatedAt = intent.UpdatedAt
		return tx.SetMulti(ctx, []record.Record{record.NewRecordWithData(r.Key(), &intent), record.NewRecordWithData(billRecord.Key(), &bill)})
	})
	return
}

func validatePostingResult(req contract4debtus.ReconcileSourceObligationsRequest, result contract4debtus.ReconcileSourceObligationsResult) error {
	if err := result.Validate(); err != nil {
		return err
	}
	if result.PostingStatus != contract4debtus.PostingStatusApplied {
		return nil
	}
	r := result.AppliedReceipt
	if r.Source != req.Source || r.Revision != req.NewRevision || r.OperationKey != req.OperationKey || r.InputDigest != req.InputDigest || r.ReceiptID == "" {
		return errors.New("debtus applied receipt does not match posting intent")
	}
	if err := validateStorageID("debtus receiptID", r.ReceiptID); err != nil {
		return err
	}
	want := make(map[string]struct{}, len(req.DesiredLines))
	for _, l := range req.DesiredLines {
		want[l.LineID] = struct{}{}
	}
	got := make(map[string]struct{}, len(r.Obligations))
	obligationIDs := map[string]struct{}{}
	for _, o := range r.Obligations {
		if err := validateStorageID("debtus receipt lineID", o.LineID); err != nil {
			return err
		}
		if _, ok := want[o.LineID]; !ok || len(o.ObligationIDs) == 0 {
			return errors.New("debtus receipt has invalid obligation mapping")
		}
		if _, dup := got[o.LineID]; dup {
			return errors.New("debtus receipt repeats obligation line")
		}
		got[o.LineID] = struct{}{}
		for _, id := range o.ObligationIDs {
			if err := validateStorageID("debtus receipt obligationID", id); err != nil {
				return err
			}
			if _, dup := obligationIDs[id]; dup {
				return errors.New("debtus receipt repeats obligation ID")
			}
			obligationIDs[id] = struct{}{}
		}
	}
	if len(got) != len(want) {
		return errors.New("debtus receipt omits an obligation line")
	}
	return nil
}

func sameReceipt(a *models4splitus.AppliedReceipt, b *contract4debtus.SourceObligationsReceipt) bool {
	if a == nil || b == nil || a.ReceiptID != b.ReceiptID || a.SourceNamespace != b.Source.Namespace || a.SpaceID != b.Source.SpaceID || a.BillID != b.Source.RecordID || a.Revision < 0 || uint64(a.Revision) != b.Revision || a.OperationKey != b.OperationKey || a.InputDigest != b.InputDigest || len(a.Obligations) != len(b.Obligations) {
		return false
	}
	aa := append([]contract4debtus.ObligationResult(nil), a.Obligations...)
	bb := append([]contract4debtus.ObligationResult(nil), b.Obligations...)
	sort.Slice(aa, func(i, j int) bool { return aa[i].LineID < aa[j].LineID })
	sort.Slice(bb, func(i, j int) bool { return bb[i].LineID < bb[j].LineID })
	for i := range aa {
		if aa[i].LineID != bb[i].LineID || len(aa[i].ObligationIDs) != len(bb[i].ObligationIDs) {
			return false
		}
		for j := range aa[i].ObligationIDs {
			if aa[i].ObligationIDs[j] != bb[i].ObligationIDs[j] {
				return false
			}
		}
	}
	return true
}

func requestFromIntent(intent models4splitus.PostingIntent) (contract4debtus.ReconcileSourceObligationsRequest, error) {
	if intent.Revision <= 0 || intent.ExpectedPreviousRevision < 0 {
		return contract4debtus.ReconcileSourceObligationsRequest{}, errors.New("persisted Splitus intent has invalid revision")
	}
	request := contract4debtus.ReconcileSourceObligationsRequest{
		Source:         contract4debtus.SourceRef{Namespace: intent.SourceNamespace, SpaceID: intent.SpaceID, RecordID: intent.BillID},
		RecorderUserID: intent.RecorderUserID, ExpectedPreviousRevision: uint64(intent.ExpectedPreviousRevision), NewRevision: uint64(intent.Revision),
		OperationKey: intent.OperationKey, InputDigest: intent.InputDigest, DesiredLines: append([]contract4debtus.ObligationLine(nil), intent.DesiredLines...),
	}
	if err := request.Validate(); err != nil {
		return contract4debtus.ReconcileSourceObligationsRequest{}, fmt.Errorf("invalid persisted Splitus posting intent: %w", err)
	}
	return request, nil
}

func receiptToStored(receipt contract4debtus.SourceObligationsReceipt) *models4splitus.AppliedReceipt {
	obligations := make([]contract4debtus.ObligationResult, len(receipt.Obligations))
	for i, obligation := range receipt.Obligations {
		obligations[i] = contract4debtus.ObligationResult{LineID: obligation.LineID, ObligationIDs: append([]string(nil), obligation.ObligationIDs...)}
	}
	return &models4splitus.AppliedReceipt{ReceiptID: receipt.ReceiptID, SourceNamespace: receipt.Source.Namespace, SpaceID: receipt.Source.SpaceID, BillID: receipt.Source.RecordID, Revision: int64(receipt.Revision), OperationKey: receipt.OperationKey, InputDigest: receipt.InputDigest, Obligations: obligations}
}

func isActionRequired(err error) bool {
	return errors.Is(err, contract4debtus.ErrInvalidRequest) || errors.Is(err, contract4debtus.ErrDigestMismatch) || errors.Is(err, contract4debtus.ErrRevisionStale) || errors.Is(err, contract4debtus.ErrOperationClash)
}
