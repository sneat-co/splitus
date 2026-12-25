// Package minorunits parses the decimal amounts of the retained legacy APIs.
package minorunits

import (
	"errors"
	"strconv"
	"strings"
)

var (
	errFormat    = errors.New("amount must be a non-negative decimal with at most two fraction digits")
	errOutOfSpan = errors.New("amount is outside the supported range")
)

// Parse converts a major-unit decimal such as "12", "12.3" or "12.34" to minor
// units without floating point. Only ASCII digits and one dot are accepted: a
// sign anywhere, including inside the fraction, is an error rather than a
// different amount.
func Parse(value string) (int64, error) {
	major, fraction, _ := strings.Cut(strings.TrimSpace(value), ".")
	if major == "" || len(fraction) > 2 || !isDigits(major) || !isDigits(fraction) {
		return 0, errFormat
	}
	minor, err := strconv.ParseInt(major+fraction+strings.Repeat("0", 2-len(fraction)), 10, 64)
	if err != nil {
		return 0, errOutOfSpan
	}
	return minor, nil
}

func isDigits(value string) bool {
	return strings.IndexFunc(value, func(r rune) bool { return r < '0' || r > '9' }) < 0
}
