package app4splitus

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/sneat-core-modules/spaceus/dbo4spaceus"
	"github.com/sneat-co/sneat-ext-contracts/splitus/contract4splitus"
	"github.com/sneat-co/sneat-go-core/coretypes"
	"github.com/sneat-co/sneat-go-core/facade"
	"github.com/sneat-co/sneat-go-core/models/dbmodels"
)

func TestListBillDetailsTreatsMissingSplitusStateAsAuthorizedEmpty(t *testing.T) {
	ctx, db := newTestDALgoDB(t)
	spaceID := coretypes.SpaceID(fmt.Sprintf("splitempty%d", time.Now().UnixNano()))
	memberID := "member-user"
	t.Cleanup(func() { deleteDALgoKeys(t, db, dbo4spaceus.NewSpaceKey(spaceID)) })
	space := dbo4spaceus.NewSpaceEntry(spaceID)
	space.Data.Type = coretypes.SpaceTypeGroup
	space.Data.Status = dbmodels.StatusActive
	space.Data.Title = "Fresh housemates"
	space.Data.UserIDs = []string{memberID}
	space.Data.CreatedAt, space.Data.UpdatedAt = time.Now().UTC(), time.Now().UTC()
	space.Data.CreatedBy, space.Data.UpdatedBy, space.Data.Version = memberID, memberID, 1
	if err := db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Insert(ctx, space.Record)
	}); err != nil {
		t.Fatal(err)
	}
	service := &Service{db: db, obligations: &lostReplyProvider{}}
	provider := &BillProviderV1{service: service, authority: testBillProviderAuthority{}, contacts: fixedActorContactResolver("member-contact")}
	request := contract4splitus.ListBillsV1Request{ContractVersion: contract4splitus.BillContractVersion, SpaceID: string(spaceID), PageSize: 10}
	memberCtx := facade.NewContextWithUserID(ctx, memberID)
	items, cursor, err := provider.ListBillDetails(memberCtx, memberID, request)
	if err != nil || cursor != nil || len(items) != 0 {
		t.Fatalf("fresh Space details = %+v, cursor=%v, err=%v", items, cursor, err)
	}
	nonmemberID := "nonmember-user"
	nonmemberCtx := facade.NewContextWithUserID(ctx, nonmemberID)
	if _, _, err = provider.ListBillDetails(nonmemberCtx, nonmemberID, request); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("nonmember error = %v, want ErrUnauthorized", err)
	}
}
