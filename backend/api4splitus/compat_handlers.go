package api4splitus

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/sneat-co/sneat-ext-contracts/splitus/contract4splitus"
	"github.com/sneat-co/splitus/backend/app4splitus"
	"github.com/sneat-co/splitus/backend/internal/minorunits"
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
	userID, ok := authorizedUser(w, r, http.MethodPost, h.auth)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)
	if err := r.ParseForm(); err != nil {
		writeError(w, fmt.Errorf("%w: invalid legacy form: %v", contract4splitus.ErrInvalidRequest, err))
		return
	}
	totalMinor, err := minorunits.Parse(r.PostFormValue("amount"))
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
	request := app4splitus.LegacyCreateBillRequest{
		OperationID: operationID(r), SpaceID: r.PostFormValue("spaceID"), BillID: r.PostFormValue("billID"),
		Title: r.PostFormValue("name"), Currency: strings.ToUpper(r.PostFormValue("currency")), TotalMinor: totalMinor,
		SplitMode: models4splitus.BotSplitMode(r.PostFormValue("split")), Members: members,
	}
	response, err := h.application.CreateLegacyBill(r.Context(), userID, request)
	writeResult(w, map[string]any{"BillEntry": legacyBillResponse(response)}, err)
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
	userID, ok := authorizedUser(w, r, http.MethodGet, h.auth)
	if !ok {
		return
	}
	response, err := h.application.ReadLegacyBill(r.Context(), userID, r.URL.Query().Get("id"))
	writeResult(w, map[string]any{"BillEntry": legacyBillResponse(response)}, err)
}

func (h *CompatibilityHandlers) CreateSplit(w http.ResponseWriter, r *http.Request) {
	userID, ok := authorizedUser(w, r, http.MethodPost, h.auth)
	if !ok {
		return
	}
	var request app4splitus.LegacyCreateSplitRequest
	if err := decodeStrictJSON(w, r, &request); err != nil {
		writeError(w, err)
		return
	}
	request.OperationID = operationID(r)
	response, err := h.application.CreateLegacySplit(r.Context(), userID, request)
	writeResult(w, response, err)
}

func (h *CompatibilityHandlers) GetSplit(w http.ResponseWriter, r *http.Request) {
	userID, ok := authorizedUser(w, r, http.MethodGet, h.auth)
	if !ok {
		return
	}
	response, err := h.application.ReadLegacySplit(r.Context(), userID, r.URL.Query().Get("spaceID"), r.URL.Query().Get("id"))
	writeResult(w, response, err)
}

func (h *CompatibilityHandlers) ListSplits(w http.ResponseWriter, r *http.Request) {
	userID, ok := authorizedUser(w, r, http.MethodGet, h.auth)
	if !ok {
		return
	}
	response, err := h.application.ListLegacySplits(r.Context(), userID, r.URL.Query().Get("spaceID"))
	writeResult(w, map[string]any{"splits": response}, err)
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

// operationID returns the client's idempotency key, or a random identity for a
// legacy client that sends none.
func operationID(r *http.Request) string {
	for _, header := range []string{idempotencyKeyHeader, "X-Request-ID"} {
		if value := strings.TrimSpace(r.Header.Get(header)); value != "" {
			return value
		}
	}
	var entropy [16]byte
	_, _ = rand.Read(entropy[:]) // crypto/rand.Read never returns an error.
	return "legacy-http-" + hex.EncodeToString(entropy[:])
}
