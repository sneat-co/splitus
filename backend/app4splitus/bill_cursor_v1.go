package app4splitus

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/sneat-co/sneat-ext-contracts/splitus/contract4splitus"
)

type billCursorV1 struct {
	Version     int    `json:"v"`
	SpaceID     string `json:"s"`
	UtilityKind string `json:"u,omitempty"`
	PeriodStart string `json:"ps,omitempty"`
	PeriodEnd   string `json:"pe,omitempty"`
	AfterBillID string `json:"a"`
	Checksum    string `json:"c"`
}

func billListFilterDigest(request contract4splitus.ListBillsV1Request) string {
	utility, start, end := "", "", ""
	if request.UtilityKind != nil {
		utility = string(*request.UtilityKind)
	}
	if request.Period != nil {
		start, end = request.Period.StartDate, request.Period.EndDate
	}
	return opaqueDigest("bill-list-v1", request.SpaceID, utility, start, end)
}
func encodeBillCursor(request contract4splitus.ListBillsV1Request, after string) string {
	cursor := billCursorV1{Version: 1, SpaceID: request.SpaceID, AfterBillID: after}
	if request.UtilityKind != nil {
		cursor.UtilityKind = string(*request.UtilityKind)
	}
	if request.Period != nil {
		cursor.PeriodStart, cursor.PeriodEnd = request.Period.StartDate, request.Period.EndDate
	}
	cursor.Checksum = cursorChecksum(cursor)
	data, _ := json.Marshal(cursor)
	return base64.RawURLEncoding.EncodeToString(data)
}
func decodeBillCursor(request contract4splitus.ListBillsV1Request) (string, error) {
	if request.Cursor == nil {
		return "", nil
	}
	data, err := base64.RawURLEncoding.DecodeString(*request.Cursor)
	if err != nil {
		return "", fmt.Errorf("%w: invalid cursor", contract4splitus.ErrInvalidRequest)
	}
	var cursor billCursorV1
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	decoderErr := decoder.Decode(&cursor)
	if decoderErr == nil {
		var trailing any
		if err := decoder.Decode(&trailing); err != io.EOF {
			decoderErr = errors.New("trailing cursor JSON")
		}
	}
	utility, start, end := "", "", ""
	if request.UtilityKind != nil {
		utility = string(*request.UtilityKind)
	}
	if request.Period != nil {
		start, end = request.Period.StartDate, request.Period.EndDate
	}
	if decoderErr != nil || cursor.Version != 1 || cursor.SpaceID != request.SpaceID || cursor.UtilityKind != utility || cursor.PeriodStart != start || cursor.PeriodEnd != end || cursor.Checksum != cursorChecksum(cursor) || validateStorageID("cursor billID", cursor.AfterBillID) != nil {
		return "", fmt.Errorf("%w: cursor does not match this bill listing", contract4splitus.ErrInvalidRequest)
	}
	return cursor.AfterBillID, nil
}
func cursorChecksum(cursor billCursorV1) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("splitus-bill-cursor-v1\x00%s\x00%s\x00%s\x00%s\x00%s", cursor.SpaceID, cursor.UtilityKind, cursor.PeriodStart, cursor.PeriodEnd, cursor.AfterBillID)))
	return hex.EncodeToString(sum[:])
}
