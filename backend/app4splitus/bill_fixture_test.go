package app4splitus

import (
	"context"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/sneat-core-modules/spaceus/dbo4spaceus"
	"github.com/sneat-co/sneat-core-modules/spaceus/facade4spaceus"
	"github.com/sneat-co/sneat-core-modules/userus/dbo4userus"
	"github.com/sneat-co/sneat-ext-contracts/contactus/contactusmodels/briefs4contactus"
	"github.com/sneat-co/sneat-ext-contracts/contactus/contactusmodels/const4contactus"
	"github.com/sneat-co/sneat-ext-contracts/debtus/contract4debtus"
	"github.com/sneat-co/sneat-ext-contracts/splitus/contract4splitus"
	"github.com/sneat-co/sneat-go-core/coretypes"
	"github.com/sneat-co/sneat-go-core/facade"
	"github.com/sneat-co/sneat-go-core/models/dbmodels"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
	"github.com/sneat-co/splitus/backend/dal4splitus"
	"github.com/sneat-co/splitus/backend/models4splitus"
	"github.com/strongo/strongoapp/person"
)

const (
	billSpaceID = "space1"
	billID1     = "bill-1"
	ownerID     = "owner-1"
	flatmateID  = "flatmate-1"
)

func asUser(userID string) context.Context {
	return facade.NewContextWithUserID(context.Background(), userID)
}

// householdDB has a Space with Splitus enabled, an owner and a flatmate.
func householdDB(t *testing.T) dal.DB {
	t.Helper()
	db := sneatcoretesting.NewInMemoryTestDB()
	created := storageNow().Add(-time.Hour)
	space := dbo4spaceus.NewSpaceEntry(coretypes.SpaceID(billSpaceID))
	space.Data.Type, space.Data.Status, space.Data.Title = coretypes.SpaceTypeGroup, dbmodels.StatusActive, "Housemates"
	space.Data.UserIDs, space.Data.Modules = []string{ownerID, flatmateID}, []string{splitusCapability}
	space.Data.CreatedAt, space.Data.CreatedBy, space.Data.UpdatedAt, space.Data.UpdatedBy, space.Data.Version = created, ownerID, created, ownerID, 1
	records := []record.Record{space.Record}
	for userID, role := range map[string]string{ownerID: const4contactus.SpaceMemberRoleOwner, flatmateID: const4contactus.SpaceMemberRoleMember} {
		user := dbo4userus.NewUserEntry(userID)
		user.Data.CreatedAt, user.Data.CreatedBy = created, userID
		user.Data.ContactBase = briefs4contactus.ContactBase{ContactBrief: briefs4contactus.ContactBrief{Type: briefs4contactus.ContactTypePerson, Gender: "unknown", AgeGroup: "unknown", Names: &person.NameFields{FirstName: userID, FullName: userID}}, Status: dbmodels.StatusActive}
		user.Data.Created = dbmodels.CreatedInfo{Client: dbmodels.RemoteClientInfo{HostOrApp: "test", RemoteAddr: "127.0.0.1"}}
		user.Data.WithPreferredLocale = dbmodels.WithPreferredLocale{PreferredLocale: "en-US"}
		user.Data.Spaces = map[string]*dbo4userus.UserSpaceBrief{billSpaceID: {SpaceBrief: space.Data.SpaceBrief, UserContactID: userID + "-contact", Roles: []string{role}}}
		user.Data.SpaceIDs = []string{billSpaceID}
		records = append(records, user.Record)
	}
	putRecords(t, db, records...)
	return db
}

func newCoreAuthorizer(t *testing.T) *CoreAuthorizer {
	t.Helper()
	authorizer, err := NewCoreAuthorizer(facade4spaceus.NewCapabilityAuthority())
	if err != nil {
		t.Fatal(err)
	}
	return authorizer
}

// scriptedDebtus is a Debtus provider whose replies a test can change.
type scriptedDebtus struct {
	canonicalPosterDebtusProvider
	during func() // runs while a reconciliation is in progress
	reply  func(*contract4debtus.ReconcileSourceObligationsResult) error
	status func(*contract4debtus.SourceObligationsStatus) error
}

func (p *scriptedDebtus) ReconcileSourceObligations(ctx context.Context, request contract4debtus.ReconcileSourceObligationsRequest) (contract4debtus.ReconcileSourceObligationsResult, error) {
	result, err := p.canonicalPosterDebtusProvider.ReconcileSourceObligations(ctx, request)
	if err == nil && p.during != nil {
		p.during()
	}
	if err == nil && p.reply != nil {
		err = p.reply(&result)
	}
	return result, err
}

func (p *scriptedDebtus) GetSourceObligationsStatus(ctx context.Context, request contract4debtus.GetSourceObligationsStatusRequest) (contract4debtus.SourceObligationsStatus, error) {
	status, err := p.canonicalPosterDebtusProvider.GetSourceObligationsStatus(ctx, request)
	if err == nil && p.status != nil {
		err = p.status(&status)
	}
	return status, err
}

// newBillProvider serves bills with the real Space authority and an agreement
// charge of 120.00 EUR for September's electricity.
func newBillProvider(t *testing.T, db dal.DB, debtus contract4debtus.SourceObligations) *BillProviderV1 {
	t.Helper()
	authorizer := newCoreAuthorizer(t)
	service, err := NewService(db, authorizer, debtus, &agreementChargeSource{charge: validAgreementCharge(billSpaceID, 12000)})
	if err != nil {
		t.Fatal(err)
	}
	provider, err := NewBillProviderV1(service, authorizer, fixedActorContactResolver("contact-a"))
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

// electricityBill is September's electricity bill recorded by the owner.
func electricityBill() contract4splitus.CreateBillV1Request {
	request := publicBillRequest()
	request.SpaceID, request.BillID, request.RecorderUserID = billSpaceID, billID1, ownerID
	request.RecurringOccurrence.HappeningID, request.RecurringOccurrence.OccurrenceID, request.RecurringOccurrence.ChargeID = "electricity-plan", "month:2026-09", "charge-2026-09"
	return request
}

// groceryBill is a bill without utility details or a recurring source.
func groceryBill(billID string) contract4splitus.CreateBillV1Request {
	request := electricityBill()
	request.BillID, request.BillKind, request.Utility, request.RecurringOccurrence = billID, contract4splitus.BillKindGeneral, nil, nil
	return request
}

// postedBill stores a bill that Debtus has applied.
func postedBill(t *testing.T, request contract4splitus.CreateBillV1Request) (dal.DB, *scriptedDebtus) {
	t.Helper()
	db, debtus := householdDB(t), &scriptedDebtus{}
	response, err := newBillProvider(t, db, debtus).CreateBill(asUser(ownerID), ownerID, request)
	if err != nil || response.Bill.Posting.Status != contract4splitus.PostingStatusApplied {
		t.Fatalf("create bill = %+v, err = %v", response, err)
	}
	return db, debtus
}

// changeStored changes one stored document as another writer, or a defect, would.
func changeStored[T any](t *testing.T, db dal.DB, key *record.Key, change func(*T)) {
	t.Helper()
	data := new(T)
	if err := db.Get(context.Background(), record.NewRecordWithData(key, data)); err != nil {
		t.Fatal(err)
	}
	change(data)
	putRecords(t, db, record.NewRecordWithData(key, data))
}

func changeBill(t *testing.T, db dal.DB, change func(*models4splitus.Bill)) {
	t.Helper()
	changeStored(t, db, dal4splitus.BillKey(billSpaceID, billID1), change)
}

func changeRevision(t *testing.T, db dal.DB, change func(*models4splitus.AllocationRevision)) {
	t.Helper()
	changeStored(t, db, dal4splitus.AllocationRevisionKey(billSpaceID, billID1, 1), change)
}

func changeIntent(t *testing.T, db dal.DB, change func(*models4splitus.PostingIntent)) {
	t.Helper()
	changeStored(t, db, dal4splitus.PostingIntentKey(billSpaceID, billOperationKey(billSpaceID, billID1, 1)), change)
}

func deleteStored(t *testing.T, db dal.DB, key *record.Key) {
	t.Helper()
	deleteDALgoKeys(t, db, key)
}
