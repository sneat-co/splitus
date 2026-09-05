package app4splitus

import (
	"testing"

	"github.com/sneat-co/splitus/backend/models4splitus"
)

func TestBotOwedAllocationsUseExactIntegerRemainders(t *testing.T) {
	tests := []struct {
		name string
		bill models4splitus.BotBillReadModel
		want []int64
	}{
		{
			name: "equal remainder belongs to creator",
			bill: models4splitus.BotBillReadModel{CreatorUserID: "creator", TotalMinor: 100, SplitMode: models4splitus.BotSplitModeEqually, Members: []models4splitus.BotBillMember{{UserID: "other"}, {UserID: "creator"}, {UserID: "third"}}},
			want: []int64{33, 34, 33},
		},
		{
			name: "weighted shares preserve every minor unit",
			bill: models4splitus.BotBillReadModel{CreatorUserID: "creator", TotalMinor: 100, SplitMode: models4splitus.BotSplitModeShares, Members: []models4splitus.BotBillMember{{UserID: "creator", Shares: 1}, {UserID: "other", Shares: 2}}},
			want: []int64{34, 66},
		},
		{
			name: "adjustments are applied before weighted allocation",
			bill: models4splitus.BotBillReadModel{CreatorUserID: "creator", TotalMinor: 100, SplitMode: models4splitus.BotSplitModeEqually, Members: []models4splitus.BotBillMember{{UserID: "creator", Adjustment: 10}, {UserID: "other"}}},
			want: []int64{55, 45},
		},
		{
			name: "exact amounts remain exact",
			bill: models4splitus.BotBillReadModel{TotalMinor: 100, SplitMode: models4splitus.BotSplitModeExactAmount, Members: []models4splitus.BotBillMember{{OwesMinor: 25}, {OwesMinor: 75}}},
			want: []int64{25, 75},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := botOwedAllocations(tt.bill)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("allocations = %v, want %v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("allocations = %v, want %v", got, tt.want)
				}
			}
		})
	}
}

func TestBotOwedAllocationsRejectInvalidExactTotal(t *testing.T) {
	bill := models4splitus.BotBillReadModel{TotalMinor: 100, SplitMode: models4splitus.BotSplitModeExactAmount, Members: []models4splitus.BotBillMember{{OwesMinor: 25}, {OwesMinor: 74}}}
	if _, err := botOwedAllocations(bill); err == nil {
		t.Fatalf("invalid exact allocation error = %v", err)
	}
}
