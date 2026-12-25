package minorunits

import (
	"math"
	"testing"
)

func TestParse(t *testing.T) {
	t.Parallel()
	for value, want := range map[string]int64{
		"0": 0, "12": 1200, "12.": 1200, "12.3": 1230, "12.34": 1234, " 0.05 ": 5, "007.10": 710,
		"92233720368547758.07": math.MaxInt64,
	} {
		if got, err := Parse(value); err != nil || got != want {
			t.Errorf("Parse(%q) = %d, %v, want %d", value, got, err, want)
		}
	}
	for value, want := range map[string]error{
		"": errFormat, ".5": errFormat, "1.234": errFormat, "1.2.3": errFormat, "1,50": errFormat, "1e3": errFormat, "١": errFormat,
		// Signs were once read as part of the digits: 1.-5 as 0.95, -0.50 as 0.50, --5 as 5.
		"-5": errFormat, "-0.50": errFormat, "--5": errFormat, "+5": errFormat, "1.-5": errFormat, "1.+5": errFormat,
		"92233720368547758.08": errOutOfSpan, "100000000000000000000": errOutOfSpan,
	} {
		if got, err := Parse(value); err != want || got != 0 {
			t.Errorf("Parse(%q) = %d, %v, want error %v", value, got, err, want)
		}
	}
}
