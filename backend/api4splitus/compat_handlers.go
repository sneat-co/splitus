package api4splitus

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/sneat-co/sneat-ext-contracts/splitus/contract4splitus"
	"github.com/sneat-co/splitus/backend/app4splitus"
	"github.com/sneat-co/splitus/backend/models4splitus"
)

const (
	LegacyCreateBillPath  = "/api4debtus/bill-create"
	LegacyGetBillPath     = "/api4debtus/bill-get"
	LegacyCreateSplitPath = "/api4splitus/create-split"
	LegacyGetSplitPath    = "/api4splitus/split"
	LegacyListSplitsPath  = "/api4splitus/splits"
	idempotencyKeyHeader  = "Idempotency-Key"
)

type CompatibilityHandlers struct {
	application app4splitus.CompatibilityApplication
	auth        AuthenticatedUserID
}

func NewCompatibilityHandlers(application app4splitus.CompatibilityApplication, auth AuthenticatedUserID) (*CompatibilityHandlers, error) {
	if application == nil {
		return nil, errors.New("splitus compatibility application is required")
	}
	if auth == nil {
		return nil, errors.New("trusted authenticated-user extractor is required")
	}
	return &CompatibilityHandlers{application: application, auth: auth}, nil
}

func (h *CompatibilityHandlers) Register(register RegisterHTTPRoute) error {
	if h == nil || register == nil {
		return errors.New("splitus compatibility route registrar is required")
	}
	register(http.MethodPost, LegacyCreateBillPath, h.CreateBill)
	register(http.MethodGet, LegacyGetBillPath, h.GetBill)
	register(http.MethodPost, LegacyCreateSplitPath, h.CreateSplit)
	register(http.MethodGet, LegacyGetSplitPath, h.GetSplit)
	register(http.MethodGet, LegacyListSplitsPath, h.ListSplits)
	return nil
}

func (h *CompatibilityHandlers) CreateBill(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.authorized(w, r, http.MethodPost)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)
	if err := r.ParseForm(); err != nil {
		writeError(w, fmt.Errorf("%w: invalid legacy form: %v", contract4splitus.ErrInvalidRequest, err))
		return
	}
	totalMinor, err := decimalMinor(r.PostFormValue("amount"))
	if err != nil {
		writeError(w, fmt.Errorf("%w: invalid legacy amount: %v", contract4splitus.ErrInvalidRequest, err))
		return
	}
	var wireMembers []legacyBillMemberWire
	if err = json.Unmarshal([]byte(r.PostFormValue("members")), &wireMembers); err != nil {
		writeError(w, fmt.Errorf("%w: invalid legacy members: %v", contract4splitus.ErrInvalidRequest, err))
		return
	}
	members := make([]app4splitus.LegacyBillMember, len(wireMembers))
	for i, member := range wireMembers {
		members[i] = app4splitus.LegacyBillMember{UserID: member.UserID, ContactID: member.ContactID, Name: member.Name, AmountMinor: member.Amount, PaidMinor: member.Paid, AdjustmentMinor: member.Adjustment, Share: member.Share}
	}
	requestID, err := operationID(r)
	if err != nil {
		writeError(w, err)
		return
	}
	request := app4splitus.LegacyCreateBillRequest{
		OperationID: requestID, SpaceID: r.PostFormValue("spaceID"), BillID: r.PostFormValue("billID"),
		Title: r.PostFormValue("name"), Currency: strings.ToUpper(r.PostFormValue("currency")), TotalMinor: totalMinor,
		SplitMode: models4splitus.BotSplitMode(r.PostFormValue("split")), Members: members,
	}
	response, err := h.application.CreateLegacyBill(r.Context(), userID, request)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"BillEntry": legacyBillResponse(response)})
}

// legacyBillMemberWire retains the exact field names and integer-minor-unit
// JSON representation used by debtus dto4debtus.BillMemberDto.
type legacyBillMemberWire struct {
	UserID     string `json:",omitempty"`
	ContactID  string `json:",omitempty"`
	Name       string `json:",omitempty"`
	Amount     int64
	Paid       int64 `json:",omitempty"`
	Share      int   `json:",omitempty"`
	Adjustment int64 `json:",omitempty"`
}

func (h *CompatibilityHandlers) GetBill(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.authorized(w, r, http.MethodGet)
	if !ok {
		return
	}
	response, err := h.application.ReadLegacyBill(r.Context(), userID, r.URL.Query().Get("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"BillEntry": legacyBillResponse(response)})
}

func (h *CompatibilityHandlers) CreateSplit(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.authorized(w, r, http.MethodPost)
	if !ok {
		return
	}
	var request app4splitus.LegacyCreateSplitRequest
	if err := decodeStrictJSON(w, r, &request); err != nil {
		writeError(w, err)
		return
	}
	requestID, err := operationID(r)
	if err != nil {
		writeError(w, err)
		return
	}
	request.OperationID = requestID
	response, err := h.application.CreateLegacySplit(r.Context(), userID, request)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *CompatibilityHandlers) GetSplit(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.authorized(w, r, http.MethodGet)
	if !ok {
		return
	}
	response, err := h.application.ReadLegacySplit(r.Context(), userID, r.URL.Query().Get("spaceID"), r.URL.Query().Get("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *CompatibilityHandlers) ListSplits(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.authorized(w, r, http.MethodGet)
	if !ok {
		return
	}
	response, err := h.application.ListLegacySplits(r.Context(), userID, r.URL.Query().Get("spaceID"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"splits": response})
}

type legacyMoneyAmount struct {
	Currency string
	Value    int64
}

type legacyBillMemberResponse struct {
	UserID     string `json:",omitempty"`
	ContactID  string `json:",omitempty"`
	Amount     int64
	Paid       int64 `json:",omitempty"`
	Share      int   `json:",omitempty"`
	Adjustment int64 `json:",omitempty"`
}

type legacyBillDTO struct {
	ID      string
	Name    string
	Amount  legacyMoneyAmount
	Members []legacyBillMemberResponse
}

func legacyBillResponse(bill models4splitus.BotBillReadModel) legacyBillDTO {
	members := make([]legacyBillMemberResponse, len(bill.Members))
	for i, member := range bill.Members {
		members[i] = legacyBillMemberResponse{UserID: member.UserID, ContactID: member.ContactID, Amount: member.OwesMinor, Paid: member.PaidMinor, Share: member.Shares, Adjustment: member.Adjustment}
	}
	return legacyBillDTO{ID: bill.Ref.BillID, Name: bill.Title, Amount: legacyMoneyAmount{Currency: bill.Currency, Value: bill.TotalMinor}, Members: members}
}

func (h *CompatibilityHandlers) authorized(w http.ResponseWriter, r *http.Request, method string) (string, bool) {
	if r.Method != method {
		w.Header().Set("Allow", method)
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: errorBody{Code: "method_not_allowed", Message: method + " is required"}})
		return "", false
	}
	userID, err := h.auth(r)
	if err != nil || userID == "" {
		writeJSON(w, http.StatusUnauthorized, errorResponse{Error: errorBody{Code: "unauthenticated", Message: "authentication is required"}})
		return "", false
	}
	return userID, true
}

func operationID(r *http.Request) (string, error) {
	if value := strings.TrimSpace(r.Header.Get(idempotencyKeyHeader)); value != "" {
		return value, nil
	}
	if value := strings.TrimSpace(r.Header.Get("X-Request-ID")); value != "" {
		return value, nil
	}
	var entropy [16]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		return "", fmt.Errorf("generate legacy request identity: %w", err)
	}
	return "legacy-http-" + hex.EncodeToString(entropy[:]), nil
}

func decimalMinor(value string) (int64, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, errors.New("amount is required")
	}
	negative := strings.HasPrefix(value, "-")
	if negative {
		value = strings.TrimPrefix(value, "-")
	}
	parts := strings.Split(value, ".")
	if len(parts) > 2 || parts[0] == "" {
		return 0, errors.New("amount must be a decimal with at most two fraction digits")
	}
	fraction := ""
	if len(parts) == 2 {
		fraction = parts[1]
	}
	if len(fraction) > 2 {
		return 0, errors.New("amount must have at most two fraction digits")
	}
	fraction += strings.Repeat("0", 2-len(fraction))
	major, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return 0, err
	}
	minor, err := strconv.ParseInt(fraction, 10, 64)
	if err != nil {
		return 0, err
	}
	if major > (1<<63-1-minor)/100 {
		return 0, errors.New("amount overflows minor units")
	}
	result := major*100 + minor
	if negative {
		result = -result
	}
	return result, nil
}
