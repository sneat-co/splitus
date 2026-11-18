package app4splitus

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/sneat-core-modules/spaceus/contract4spaceus"
	"github.com/sneat-co/sneat-ext-contracts/calendarius/calendariusmodels"
	"github.com/sneat-co/sneat-ext-contracts/debtus/contract4debtus"
	"github.com/sneat-co/sneat-ext-contracts/splitus/contract4splitus"
	"github.com/sneat-co/sneat-go-core/coretypes"
	"github.com/sneat-co/splitus/backend/dal4splitus"
	"github.com/sneat-co/splitus/backend/models4splitus"
)

var (
	ErrUnauthorized = errors.New("splitus bill mutation is not authorized")
	ErrConflict     = errors.New("splitus bill command conflicts with persisted state")
)

// MaxBillParticipants bounds allocation and digest work even when every
// participant has zero net obligation and the Debtus request has no lines.
const MaxBillParticipants = 256

type Authorizer interface {
	AuthorizeBillMutation(context.Context, dal.ReadwriteTransaction, AuthorizationRequest) error
}

// FinancialOccurrenceSource is implemented by Calendarius and wired by the
// host. Resolution runs in the bill transaction so a new bill cannot capture a
// source value that changed between validation and persistence.
type FinancialOccurrenceSource interface {
	ResolveFinancialOccurrence(context.Context, dal.ReadwriteTransaction, string, calendariusmodels.FinancialOccurrenceQuery, string) (calendariusmodels.FinancialOccurrenceCandidate, error)
}

type FinancialAgreementChargeSource interface {
	ResolveFinancialAgreementCharge(context.Context, dal.ReadwriteTransaction, string, calendariusmodels.FinancialAgreementChargeQuery, string, string, string) (calendariusmodels.FinancialAgreementChargeFact, error)
}

const (
	AuthorityModeAdmin  = "admin"
	AuthorityModeEditor = "editor"
	AuthorityModeMember = "member"
	ActionSaveBill      = "bill.save"
	ActionPostBill      = "bill.post"
	ActionGrantEditor   = "editor.grant"
	ActionRevokeEditor  = "editor.revoke"
	ActionReadBill      = "bill.read"
	ActionListBills     = "bill.list"
)

type Authorization struct {
	reservation   contract4spaceus.Reservation
	mode          string
	grantRevision int64
}

type AuthorizationRequest struct {
	SpaceID, ActorID, Action, PayloadDigest string
	SubjectUserID                           string
	Authorization                           Authorization
}

func AuthorityCommandID(spaceID, actorID, action, payloadDigest string, grantRevision int64) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("splitus:%s:%s:%s:%s:%d", action, spaceID, actorID, payloadDigest, grantRevision)))
	return hex.EncodeToString(sum[:])
}

func commandDigest(commandID string) string {
	sum := sha256.Sum256([]byte(commandID))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

type SaveBillCommand struct {
	SpaceID             string
	BillID              string
	Title               string
	TitlePresent        bool
	ContractVersion     int
	BillKind            string
	Currency            string
	TotalMinor          int64
	RecorderUserID      string
	Revision            uint64
	Participants        []models4splitus.ParticipantAllocation
	PaidAllocations     []models4splitus.BillAllocation
	OwedAllocations     []models4splitus.BillAllocation
	Utility             *models4splitus.UtilityDetails
	RecurringOccurrence *models4splitus.RecurringOccurrence
	Authorization       Authorization
}

type Service struct {
	db          dal.DB
	authorizer  Authorizer
	obligations contract4debtus.SourceObligations
	gate        WriterGate
	now         func() time.Time
	occurrences FinancialOccurrenceSource
	charges     FinancialAgreementChargeSource
}

// Application is the module-owned Go port for trusted host and bot adapters.
// Browser wire DTOs are deliberately outside this interface; when consumers
// need them they belong in the published extension contracts.
type Application interface {
	SaveBill(context.Context, SaveBillCommand) (models4splitus.PostingIntent, error)
	PostBill(context.Context, string, string, string, Authorization) (models4splitus.PostingIntent, error)
	ReadBill(context.Context, ReadBillCommand) (models4splitus.Bill, error)
	GrantBillEditor(context.Context, GrantEditorCommand) (models4splitus.BillEditorGrant, error)
	RevokeBillEditor(context.Context, GrantEditorCommand) (models4splitus.BillEditorGrant, error)
}

var _ Application = (*Service)(nil)

func NewService(db dal.DB, authorizer Authorizer, obligations contract4debtus.SourceObligations, occurrences ...FinancialOccurrenceSource) (*Service, error) {
	return newServiceWithWriterGate(db, authorizer, obligations, activeWriterGate{}, occurrences...)
}

func newServiceWithWriterGate(db dal.DB, authorizer Authorizer, obligations contract4debtus.SourceObligations, gate WriterGate, occurrenceSources ...FinancialOccurrenceSource) (*Service, error) {
	if db == nil {
		return nil, errors.New("splitus database is required")
	}
	if authorizer == nil {
		return nil, errors.New("trusted Splitus authorizer is required")
	}
	if obligations == nil {
		return nil, errors.New("debtus source obligations provider is required")
	}
	if gate == nil {
		return nil, errors.New("splitus writer gate is required")
	}
	if len(occurrenceSources) > 1 || (len(occurrenceSources) == 1 && occurrenceSources[0] == nil) {
		return nil, errors.New("at most one non-nil financial occurrence source is allowed")
	}
	var occurrences FinancialOccurrenceSource
	if len(occurrenceSources) == 1 {
		occurrences = occurrenceSources[0]
	}
	charges, _ := occurrences.(FinancialAgreementChargeSource)
	return &Service{db: db, authorizer: authorizer, obligations: obligations, gate: gate, now: storageNow, occurrences: occurrences, charges: charges}, nil
}

func (s *Service) SaveBill(ctx context.Context, cmd SaveBillCommand) (models4splitus.PostingIntent, error) {
	revision, request, err := buildRevision(cmd)
	if err != nil {
		return models4splitus.PostingIntent{}, err
	}
	lease, err := s.gate.Enter(ctx, WriterSplitus, "bill.save")
	if err != nil {
		return models4splitus.PostingIntent{}, err
	}
	defer releaseLease(ctx, lease)
	now := s.now().UTC()
	intent := models4splitus.PostingIntent{SpaceID: cmd.SpaceID, BillID: cmd.BillID, Revision: int64(cmd.Revision), OperationKey: request.OperationKey, InputDigest: request.InputDigest, AllocationDigest: revision.AllocationDigest, RecorderUserID: cmd.RecorderUserID, AuthorityMode: cmd.Authorization.mode, EditorGrantRevision: cmd.Authorization.grantRevision, Status: contract4debtus.PostingStatusPending, SourceNamespace: request.Source.Namespace, ExpectedPreviousRevision: int64(request.ExpectedPreviousRevision), DesiredLines: request.DesiredLines, CreatedAt: now, UpdatedAt: now}
	err = s.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		if err := s.authorizer.AuthorizeBillMutation(ctx, tx, AuthorizationRequest{SpaceID: cmd.SpaceID, ActorID: cmd.RecorderUserID, Action: ActionSaveBill, PayloadDigest: revision.AllocationDigest, Authorization: cmd.Authorization}); err != nil {
			return fmt.Errorf("%w: %v", ErrUnauthorized, err)
		}
		intentRecord := record.NewRecordWithData(dal4splitus.PostingIntentKey(cmd.SpaceID, request.OperationKey), &models4splitus.PostingIntent{})
		if err := tx.Get(ctx, intentRecord); err == nil {
			existing := intentRecord.Data().(*models4splitus.PostingIntent)
			if existing.InputDigest != request.InputDigest || existing.AllocationDigest != revision.AllocationDigest || existing.SpaceID != cmd.SpaceID || existing.BillID != cmd.BillID || existing.Revision != int64(cmd.Revision) {
				return ErrConflict
			}
			billRecord := record.NewRecordWithData(dal4splitus.BillKey(cmd.SpaceID, cmd.BillID), &models4splitus.Bill{})
			revisionRecord := record.NewRecordWithData(dal4splitus.AllocationRevisionKey(cmd.SpaceID, cmd.BillID, cmd.Revision), &models4splitus.AllocationRevision{})
			if err := tx.GetMulti(ctx, []record.Record{billRecord, revisionRecord}); err != nil {
				return err
			}
			bill := billRecord.Data().(*models4splitus.Bill)
			storedRevision := revisionRecord.Data().(*models4splitus.AllocationRevision)
			if bill.SpaceID != cmd.SpaceID || bill.BillID != cmd.BillID || bill.LatestDigest != revision.AllocationDigest || storedRevision.SpaceID != cmd.SpaceID || storedRevision.BillID != cmd.BillID || storedRevision.AllocationDigest != revision.AllocationDigest {
				return ErrConflict
			}
			intent = *existing
			return nil
		} else if !record.IsNotFound(err) {
			return err
		}
		billRecord := record.NewRecordWithData(dal4splitus.BillKey(cmd.SpaceID, cmd.BillID), &models4splitus.Bill{})
		if err := tx.Get(ctx, billRecord); err == nil {
			return ErrConflict
		} else if !record.IsNotFound(err) {
			return err
		}
		resolvedSourceEffects, err := s.validateFinancialOccurrence(ctx, tx, cmd)
		if err != nil {
			return err
		}
		contractVersion := cmd.ContractVersion
		if contractVersion == 0 {
			contractVersion = 1
		}
		bill := models4splitus.Bill{ContractVersion: contractVersion, SpaceID: cmd.SpaceID, BillID: cmd.BillID, Title: cmd.Title, TitlePresent: cmd.TitlePresent, BillKind: cmd.BillKind, Currency: cmd.Currency, TotalMinor: cmd.TotalMinor, PaidAllocations: cloneBillAllocations(cmd.PaidAllocations), OwedAllocations: cloneBillAllocations(cmd.OwedAllocations), Utility: cloneUtility(cmd.Utility), RecurringOccurrence: cloneRecurringOccurrence(cmd.RecurringOccurrence), ResolvedSourceEffects: resolvedSourceEffects, LatestRevision: int64(cmd.Revision), LatestDigest: revision.AllocationDigest, OperationKey: request.OperationKey, PostingStatus: contract4debtus.PostingStatusPending, RecorderUserID: cmd.RecorderUserID, CreatedAt: now, UpdatedAt: now}
		revision.CreatedAt = now
		return tx.InsertMulti(ctx, []record.Record{
			record.NewRecordWithData(dal4splitus.BillKey(cmd.SpaceID, cmd.BillID), &bill),
			record.NewRecordWithData(dal4splitus.AllocationRevisionKey(cmd.SpaceID, cmd.BillID, cmd.Revision), &revision),
			record.NewRecordWithData(dal4splitus.PostingIntentKey(cmd.SpaceID, request.OperationKey), &intent),
		})
	})
	return intent, err
}

func (s *Service) validateFinancialOccurrence(ctx context.Context, tx dal.ReadwriteTransaction, cmd SaveBillCommand) ([]models4splitus.ResolvedSourceEffect, error) {
	occurrence := cmd.RecurringOccurrence
	if occurrence == nil {
		return nil, nil
	}
	if s.occurrences == nil {
		return nil, errors.New("calendarius financial occurrence source is unavailable")
	}
	if cmd.Utility == nil {
		return nil, fmt.Errorf("%w: recurring occurrence requires utility period", contract4splitus.ErrInvalidRequest)
	}
	if s.charges != nil {
		return s.validateFinancialAgreementCharge(ctx, tx, cmd)
	}
	query := calendariusmodels.FinancialOccurrenceQuery{
		SpaceID: cmd.SpaceID, HappeningID: occurrence.HappeningID,
		FromDate: cmd.Utility.Period.StartDate, ToDate: cmd.Utility.Period.EndDate,
	}
	if err := query.Validate(); err != nil {
		return nil, fmt.Errorf("%w: invalid recurring occurrence query: %v", contract4splitus.ErrInvalidRequest, err)
	}
	candidate, err := s.occurrences.ResolveFinancialOccurrence(ctx, tx, cmd.RecorderUserID, query, occurrence.OccurrenceID)
	if err != nil {
		if errors.Is(err, calendariusmodels.ErrFinancialOccurrenceUnauthorized) {
			return nil, ErrUnauthorized
		}
		if errors.Is(err, calendariusmodels.ErrFinancialOccurrenceNotFound) {
			return nil, fmt.Errorf("%w: recurring occurrence does not exist in this Space and period", contract4splitus.ErrInvalidRequest)
		}
		return nil, fmt.Errorf("resolve Calendarius financial occurrence: %w", err)
	}
	if candidate.HappeningID != occurrence.HappeningID || candidate.OccurrenceID != occurrence.OccurrenceID {
		return nil, ErrConflict
	}
	switch candidate.PricingAvailability {
	case calendariusmodels.FinancialPricingAvailable:
		if candidate.ExpectedMinor == nil || occurrence.ExpectedMinor == nil || *candidate.ExpectedMinor != *occurrence.ExpectedMinor || candidate.Currency != cmd.Currency {
			return nil, fmt.Errorf("%w: recurring occurrence expected amount or currency is stale", ErrConflict)
		}
		if candidate.PriceID == "" || candidate.PriceRevision < 1 {
			return nil, errors.New("calendarius financial occurrence lacks auditable price identity")
		}
		contacts := make([]models4splitus.ResolvedSourceContactLink, len(candidate.ContactLinks))
		for i, link := range candidate.ContactLinks {
			contacts[i] = models4splitus.ResolvedSourceContactLink{ContactID: link.ContactID, Roles: append([]string(nil), link.Roles...)}
		}
		return []models4splitus.ResolvedSourceEffect{{
			PriceID: candidate.PriceID, PriceRevision: candidate.PriceRevision,
			ExpectedMinor: *candidate.ExpectedMinor, SourceAttributionCaptured: true,
			AssetIDs: append([]string(nil), candidate.AssetIDs...), ContactLinks: contacts,
		}}, nil
	case calendariusmodels.FinancialPricingAmbiguous, calendariusmodels.FinancialPricingUnsupported:
		if occurrence.ExpectedMinor != nil {
			return nil, fmt.Errorf("%w: recurring occurrence pricing is unavailable", ErrConflict)
		}
	default:
		return nil, errors.New("recurring occurrence pricing availability is invalid")
	}
	return nil, nil
}

func (s *Service) validateFinancialAgreementCharge(ctx context.Context, tx dal.ReadwriteTransaction, cmd SaveBillCommand) ([]models4splitus.ResolvedSourceEffect, error) {
	occurrence := cmd.RecurringOccurrence
	period := cmd.Utility.Period
	start, err := time.Parse(time.DateOnly, period.StartDate)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid utility period", contract4splitus.ErrInvalidRequest)
	}
	query := calendariusmodels.FinancialAgreementChargeQuery{ReportingSpaceID: cmd.SpaceID, FromMonthISO: start.Format("2006-01"), Months: 1, PageSize: 256}
	charge, err := s.charges.ResolveFinancialAgreementCharge(ctx, tx, cmd.RecorderUserID, query, occurrence.HappeningID, occurrence.OccurrenceID, occurrence.ChargeID)
	if err != nil {
		switch {
		case errors.Is(err, calendariusmodels.ErrFinancialOccurrenceUnauthorized):
			return nil, ErrUnauthorized
		case errors.Is(err, calendariusmodels.ErrFinancialOccurrenceNotFound), errors.Is(err, calendariusmodels.ErrFinancialOccurrenceQueryTooBroad):
			return nil, fmt.Errorf("%w: selected financial agreement charge is missing or ambiguous", contract4splitus.ErrInvalidRequest)
		default:
			return nil, fmt.Errorf("resolve Calendarius financial agreement charge: %w", err)
		}
	}
	if err = charge.Validate(); err != nil {
		return nil, fmt.Errorf("invalid Calendarius financial agreement charge: %w", err)
	}
	if charge.Status != calendariusmodels.FinancialChargeStatusAvailable || !charge.InvoiceReconciliationEligible || charge.Direction != calendariusmodels.FinancialChargeDirectionExpense || charge.OwnerSpaceID != cmd.SpaceID || charge.ReportingSpaceID != cmd.SpaceID || charge.HappeningID != occurrence.HappeningID || charge.OccurrenceID != occurrence.OccurrenceID || (occurrence.ChargeID != "" && charge.ChargeID != occurrence.ChargeID) || charge.Currency != cmd.Currency || occurrence.ExpectedMinor == nil || charge.AmountMinor == nil || *charge.AmountMinor != *occurrence.ExpectedMinor || charge.EconomicPeriod.StartDate != period.StartDate || charge.EconomicPeriod.EndDate != period.EndDate {
		return nil, fmt.Errorf("%w: selected financial agreement charge is stale or incompatible", ErrConflict)
	}
	contacts := make([]models4splitus.ResolvedSourceAttribution, len(charge.ContactAttributions))
	for i, allocation := range charge.ContactAttributions {
		contacts[i] = models4splitus.ResolvedSourceAttribution{ID: allocation.ID, AmountMinor: allocation.AmountMinor}
	}
	assets := make([]models4splitus.ResolvedSourceAttribution, len(charge.AssetAttributions))
	for i, allocation := range charge.AssetAttributions {
		assets[i] = models4splitus.ResolvedSourceAttribution{ID: allocation.ID, AmountMinor: allocation.AmountMinor}
	}
	return []models4splitus.ResolvedSourceEffect{{
		PriceID: charge.AcceptedPrice.PriceID, PriceRevision: charge.AcceptedPrice.PriceRevision, ExpectedMinor: *charge.AmountMinor, SourceAttributionCaptured: true,
		OwnerSpaceID: charge.OwnerSpaceID, AgreementID: charge.AgreementID, EnrollmentID: charge.EnrollmentID, ChargeID: charge.ChargeID, OccurrenceID: charge.OccurrenceID,
		Direction: charge.Direction, TemporalBasis: charge.TemporalBasis, EconomicPeriod: &models4splitus.BillingPeriod{StartDate: charge.EconomicPeriod.StartDate, EndDate: charge.EconomicPeriod.EndDate}, InvoiceReconciliationEligible: true,
		ContactAttributions: contacts, AssetAttributions: assets,
	}}, nil
}

func buildRevision(cmd SaveBillCommand) (models4splitus.AllocationRevision, contract4debtus.ReconcileSourceObligationsRequest, error) {
	if err := coretypes.ValidateSpaceID(coretypes.SpaceID(cmd.SpaceID)); err != nil {
		return models4splitus.AllocationRevision{}, contract4debtus.ReconcileSourceObligationsRequest{}, err
	}
	if err := validateStorageID("spaceID", cmd.SpaceID); err != nil {
		return models4splitus.AllocationRevision{}, contract4debtus.ReconcileSourceObligationsRequest{}, err
	}
	if err := validateStorageID("billID", cmd.BillID); err != nil {
		return models4splitus.AllocationRevision{}, contract4debtus.ReconcileSourceObligationsRequest{}, err
	}
	if err := validateStorageID("recorderUserID", cmd.RecorderUserID); err != nil {
		return models4splitus.AllocationRevision{}, contract4debtus.ReconcileSourceObligationsRequest{}, err
	}
	if len(cmd.Currency) != 3 || cmd.Currency[0] < 'A' || cmd.Currency[0] > 'Z' || cmd.Currency[1] < 'A' || cmd.Currency[1] > 'Z' || cmd.Currency[2] < 'A' || cmd.Currency[2] > 'Z' {
		return models4splitus.AllocationRevision{}, contract4debtus.ReconcileSourceObligationsRequest{}, errors.New("currency must be three uppercase letters")
	}
	if cmd.TotalMinor <= 0 || cmd.Revision != 1 {
		return models4splitus.AllocationRevision{}, contract4debtus.ReconcileSourceObligationsRequest{}, errors.New("initial bill requires positive total and revision 1")
	}
	if len(cmd.Participants) > MaxBillParticipants {
		return models4splitus.AllocationRevision{}, contract4debtus.ReconcileSourceObligationsRequest{}, fmt.Errorf("participants exceeds maximum of %d", MaxBillParticipants)
	}
	participants := append([]models4splitus.ParticipantAllocation(nil), cmd.Participants...)
	sort.Slice(participants, func(i, j int) bool { return participants[i].ContactID < participants[j].ContactID })
	var paidTotal, owedTotal int64
	seen := map[string]bool{}
	for _, p := range participants {
		if err := validateStorageID("contactID", p.ContactID); err != nil {
			return models4splitus.AllocationRevision{}, contract4debtus.ReconcileSourceObligationsRequest{}, err
		}
		if seen[p.ContactID] || p.PaidMinor < 0 || p.OwesMinor < 0 {
			return models4splitus.AllocationRevision{}, contract4debtus.ReconcileSourceObligationsRequest{}, errors.New("participants must be unique with non-negative amounts")
		}
		seen[p.ContactID] = true
		var ok bool
		if paidTotal, ok = checkedAdd(paidTotal, p.PaidMinor); !ok {
			return models4splitus.AllocationRevision{}, contract4debtus.ReconcileSourceObligationsRequest{}, errors.New("paid total overflows")
		}
		if owedTotal, ok = checkedAdd(owedTotal, p.OwesMinor); !ok {
			return models4splitus.AllocationRevision{}, contract4debtus.ReconcileSourceObligationsRequest{}, errors.New("owed total overflows")
		}
	}
	if len(participants) < 2 || paidTotal != cmd.TotalMinor || owedTotal != cmd.TotalMinor {
		return models4splitus.AllocationRevision{}, contract4debtus.ReconcileSourceObligationsRequest{}, errors.New("paid and owed totals must equal bill total")
	}
	lines, err := allocate(cmd.SpaceID, cmd.Currency, participants)
	if err != nil {
		return models4splitus.AllocationRevision{}, contract4debtus.ReconcileSourceObligationsRequest{}, err
	}
	allocationDigest := digestAllocation(cmd, participants, lines)
	opKey := "splitus-bill-" + opaqueDigest(cmd.SpaceID, cmd.BillID, fmt.Sprint(cmd.Revision))
	req := contract4debtus.ReconcileSourceObligationsRequest{Source: contract4debtus.SourceRef{Namespace: contract4debtus.SourceNamespaceSplitus, SpaceID: cmd.SpaceID, RecordID: cmd.BillID}, RecorderUserID: cmd.RecorderUserID, ExpectedPreviousRevision: 0, NewRevision: cmd.Revision, OperationKey: opKey, DesiredLines: lines}
	req.InputDigest, err = req.CanonicalInputDigest()
	if err != nil {
		return models4splitus.AllocationRevision{}, contract4debtus.ReconcileSourceObligationsRequest{}, err
	}
	if err = req.Validate(); err != nil {
		return models4splitus.AllocationRevision{}, contract4debtus.ReconcileSourceObligationsRequest{}, err
	}
	return models4splitus.AllocationRevision{SpaceID: cmd.SpaceID, BillID: cmd.BillID, Revision: int64(cmd.Revision), RecorderUserID: cmd.RecorderUserID, Currency: cmd.Currency, TotalMinor: cmd.TotalMinor, Participants: participants, DesiredLines: lines, AllocationDigest: allocationDigest}, req, nil
}

type balance struct {
	id     string
	amount int64
}

func allocate(spaceID, currency string, ps []models4splitus.ParticipantAllocation) ([]contract4debtus.ObligationLine, error) {
	var debtors, creditors []balance
	for _, p := range ps {
		if p.OwesMinor > p.PaidMinor {
			debtors = append(debtors, balance{p.ContactID, p.OwesMinor - p.PaidMinor})
		}
		if p.PaidMinor > p.OwesMinor {
			creditors = append(creditors, balance{p.ContactID, p.PaidMinor - p.OwesMinor})
		}
	}
	capacity := len(debtors) + len(creditors) - 1
	if capacity < 0 {
		capacity = 0
	}
	lines := make([]contract4debtus.ObligationLine, 0, capacity)
	for di, ci := 0, 0; di < len(debtors) && ci < len(creditors); {
		amount := debtors[di].amount
		if creditors[ci].amount < amount {
			amount = creditors[ci].amount
		}
		debtor, creditor := debtors[di].id, creditors[ci].id
		lines = append(lines, contract4debtus.ObligationLine{LineID: "from-" + opaqueDigest(debtor) + "-to-" + opaqueDigest(creditor), Debtor: contract4debtus.ContactRef{SpaceID: spaceID, ContactID: debtor}, Creditor: contract4debtus.ContactRef{SpaceID: spaceID, ContactID: creditor}, Currency: currency, AmountMinor: amount})
		debtors[di].amount -= amount
		creditors[ci].amount -= amount
		if debtors[di].amount == 0 {
			di++
		}
		if creditors[ci].amount == 0 {
			ci++
		}
	}
	return lines, nil
}

func checkedAdd(a, b int64) (int64, bool) {
	if b > 0 && a > math.MaxInt64-b {
		return 0, false
	}
	return a + b, true
}
func validateID(name, value string) error {
	if !utf8.ValidString(value) {
		return fmt.Errorf("%s is not valid UTF-8", name)
	}
	if value == "" || strings.TrimSpace(value) != value || len(value) > 512 {
		return fmt.Errorf("%s is empty, padded, or too long", name)
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%s contains control character", name)
		}
	}
	return nil
}
func validateStorageID(name, value string) error {
	if err := validateID(name, value); err != nil {
		return err
	}
	if strings.Contains(value, "/") || value == "." || value == ".." || strings.HasPrefix(value, "__") && strings.HasSuffix(value, "__") {
		return fmt.Errorf("%s is not storage-safe", name)
	}
	return nil
}

func validateOpaqueID(name, value string) error {
	if !utf8.ValidString(value) || value == "" || len(value) > 512 {
		return fmt.Errorf("%s is empty, too long, or not valid UTF-8", name)
	}
	return nil
}
func opaqueDigest(values ...string) string {
	h := sha256.New()
	for _, v := range values {
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], uint64(len(v)))
		_, _ = h.Write(b[:])
		_, _ = h.Write([]byte(v))
	}
	return hex.EncodeToString(h.Sum(nil))
}
func digestAllocation(cmd SaveBillCommand, ps []models4splitus.ParticipantAllocation, lines []contract4debtus.ObligationLine) string {
	values := []string{"splitus-allocation-v1", cmd.SpaceID, cmd.BillID, fmt.Sprint(cmd.ContractVersion), fmt.Sprint(cmd.TitlePresent), cmd.Title, cmd.BillKind, cmd.Currency, fmt.Sprint(cmd.TotalMinor), fmt.Sprint(cmd.Revision)}
	for _, a := range cmd.PaidAllocations {
		values = append(values, "paid", a.AllocationID, a.ContactID, fmt.Sprint(a.AmountMinor))
	}
	for _, a := range cmd.OwedAllocations {
		values = append(values, "owed", a.AllocationID, a.ContactID, fmt.Sprint(a.AmountMinor))
	}
	if cmd.Utility != nil {
		values = append(values, "utility", cmd.Utility.UtilityKind, cmd.Utility.ProviderName, cmd.Utility.Period.StartDate, cmd.Utility.Period.EndDate)
	}
	if occurrence := cmd.RecurringOccurrence; occurrence != nil {
		values = append(values, "occurrence", occurrence.HappeningID, occurrence.OccurrenceID, occurrence.ChargeID, optionalMinor(occurrence.ExpectedMinor), optionalMinor(occurrence.StandingChargeMinor), occurrence.ExpectedComparison)
		if occurrence.PreviousComparable != nil {
			values = append(values, "previous", occurrence.PreviousComparable.BillID, fmt.Sprint(occurrence.PreviousComparable.ActualMinor), occurrence.PreviousComparable.Comparison)
		}
	}
	for _, p := range ps {
		values = append(values, p.ContactID, fmt.Sprint(p.PaidMinor), fmt.Sprint(p.OwesMinor))
	}
	for _, l := range lines {
		values = append(values, l.LineID, l.Debtor.ContactID, l.Creditor.ContactID, fmt.Sprint(l.AmountMinor))
	}
	return opaqueDigest(values...)
}

func optionalMinor(value *int64) string {
	if value == nil {
		return "nil"
	}
	return fmt.Sprint(*value)
}

func cloneBillAllocations(in []models4splitus.BillAllocation) []models4splitus.BillAllocation {
	return append([]models4splitus.BillAllocation(nil), in...)
}

func cloneUtility(in *models4splitus.UtilityDetails) *models4splitus.UtilityDetails {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

func cloneRecurringOccurrence(in *models4splitus.RecurringOccurrence) *models4splitus.RecurringOccurrence {
	if in == nil {
		return nil
	}
	out := *in
	if in.ExpectedMinor != nil {
		value := *in.ExpectedMinor
		out.ExpectedMinor = &value
	}
	if in.StandingChargeMinor != nil {
		value := *in.StandingChargeMinor
		out.StandingChargeMinor = &value
	}
	if in.PreviousComparable != nil {
		value := *in.PreviousComparable
		out.PreviousComparable = &value
	}
	return &out
}

// storageNow is the services' default clock. It truncates to dal.TimePrecision
// so a value returned to a caller equals the value read back from storage on a
// lost-reply replay (DALgo adapters keep at most microseconds).
func storageNow() time.Time {
	return dal.NormalizeTime(time.Now())
}
