package dal4splitus

import (
	"strings"
	"testing"

	"github.com/dal-go/record"
	"github.com/sneat-co/splitus/backend/models4splitus"
)

func TestKeysAreScopedToTheSpaceAndStable(t *testing.T) {
	t.Parallel()
	const parent = "spaces/space1/ext/splitus/"
	// The digests are the names of documents that are already stored.
	for name, tc := range map[string]struct {
		key  *record.Key
		want string
	}{
		"bill":     {BillKey("space1", "bill-1"), parent + models4splitus.BillsCollection + "/bill-1"},
		"revision": {AllocationRevisionKey("space1", "bill-1", 1), parent + models4splitus.AllocationRevisionsCollection + "/0cfe43868e9bc030fff8ed480b4d206b3b9e2db967c6525049e9fd0664640d0e"},
		"intent":   {PostingIntentKey("space1", "op-1"), parent + models4splitus.PostingIntentsCollection + "/a0794e9148bab95a66cba04aa034c5cdb2e17548af5be539e680ac9df7117771"},
		"grant":    {BillEditorGrantKey("space1", "user-1"), parent + models4splitus.BillEditorGrantsCollection + "/036932703505767d55c8490f05777c3cb0f8eae550bc7e414368a1278c437531"},
	} {
		if got := tc.key.String(); got != tc.want {
			t.Errorf("%s key = %s, want %s", name, got, tc.want)
		}
	}
	if AllocationRevisionKey("space1", "bill-1", 2).ID == AllocationRevisionKey("space1", "bill-1", 1).ID {
		t.Error("revisions of a bill share a key")
	}
	if strings.Contains(PostingIntentKey("space1", "op/1").ID.(string), "/") {
		t.Error("operation key leaks into the document path")
	}
}
