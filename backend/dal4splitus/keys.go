package dal4splitus

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"github.com/dal-go/record"
	"github.com/sneat-co/sneat-core-modules/spaceus/dbo4spaceus"
	"github.com/sneat-co/sneat-go-core/coretypes"
	"github.com/sneat-co/splitus/backend/models4splitus"
)

const ModuleID coretypes.ExtID = "splitus"

func BillKey(spaceID, billID string) *record.Key {
	return dbo4spaceus.NewSpaceModuleItemKey(coretypes.SpaceID(spaceID), ModuleID, models4splitus.BillsCollection, billID)
}

func AllocationRevisionKey(spaceID, billID string, revision uint64) *record.Key {
	return dbo4spaceus.NewSpaceModuleItemKey(coretypes.SpaceID(spaceID), ModuleID, models4splitus.AllocationRevisionsCollection, opaqueID("allocation", billID, revision))
}

func PostingIntentKey(spaceID, operationKey string) *record.Key {
	return dbo4spaceus.NewSpaceModuleItemKey(coretypes.SpaceID(spaceID), ModuleID, models4splitus.PostingIntentsCollection, opaqueID("posting", operationKey, 0))
}

func BillEditorGrantKey(spaceID, userID string) *record.Key {
	return dbo4spaceus.NewSpaceModuleItemKey(coretypes.SpaceID(spaceID), ModuleID, models4splitus.BillEditorGrantsCollection, opaqueID("editor", userID, 0))
}

func opaqueID(kind, value string, revision uint64) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("splitus:%s:%d:%s", kind, revision, value)))
	return hex.EncodeToString(sum[:])
}
