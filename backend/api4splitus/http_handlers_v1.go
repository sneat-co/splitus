package api4splitus

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"

	"github.com/dal-go/record"
	"github.com/sneat-co/sneat-ext-contracts/splitus/contract4splitus"
	"github.com/sneat-co/sneat-go-core/facade"
	"github.com/sneat-co/splitus/backend/app4splitus"
)

const (
	CreateBillV1Path = "/v0/api4splitus/bills/create"
	GetBillV1Path    = "/v0/api4splitus/bills/get"
	ListBillsV1Path  = "/v0/api4splitus/bills/list"
	maxRequestBytes  = 1 << 20
)

type AuthenticatedUserID func(*http.Request) (string, error)
type RegisterHTTPRoute func(method, path string, handler http.HandlerFunc)

type BillHandlersV1 struct {
	service contract4splitus.BillServiceV1
	auth    AuthenticatedUserID
}

func NewBillHandlersV1(service contract4splitus.BillServiceV1, auth AuthenticatedUserID) (*BillHandlersV1, error) {
	if service == nil {
		return nil, errors.New("Splitus bill service is required")
	}
	if auth == nil {
		return nil, errors.New("trusted authenticated-user extractor is required")
	}
	return &BillHandlersV1{service: service, auth: auth}, nil
}

// RegisterHTTPRoutes is the narrow host wiring port. Its callback is
// structurally identical to sneat-go-core/extension.HTTPHandleFunc without
// coupling the Splitus application package to a host module.
func RegisterHTTPRoutes(register RegisterHTTPRoute, service contract4splitus.BillServiceV1, auth AuthenticatedUserID) error {
	handlers, err := NewBillHandlersV1(service, auth)
	if err != nil {
		return err
	}
	return handlers.Register(register)
}

func (h *BillHandlersV1) Register(register RegisterHTTPRoute) error {
	if h == nil || register == nil {
		return errors.New("Splitus bill route registrar is required")
	}
	register(http.MethodPost, CreateBillV1Path, h.CreateBill)
	register(http.MethodPost, GetBillV1Path, h.GetBill)
	register(http.MethodPost, ListBillsV1Path, h.ListBills)
	return nil
}

func (h *BillHandlersV1) CreateBill(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.authorized(w, r)
	if !ok {
		return
	}
	var request contract4splitus.CreateBillV1Request
	if err := decodeStrictJSON(w, r, &request); err != nil {
		writeError(w, err)
		return
	}
	response, err := h.service.CreateBill(facade.NewContextWithUserID(r.Context(), userID), userID, request)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *BillHandlersV1) GetBill(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.authorized(w, r)
	if !ok {
		return
	}
	var request contract4splitus.GetBillV1Request
	if err := decodeStrictJSON(w, r, &request); err != nil {
		writeError(w, err)
		return
	}
	response, err := h.service.GetBill(facade.NewContextWithUserID(r.Context(), userID), userID, request)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *BillHandlersV1) ListBills(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.authorized(w, r)
	if !ok {
		return
	}
	var request contract4splitus.ListBillsV1Request
	if err := decodeStrictJSON(w, r, &request); err != nil {
		writeError(w, err)
		return
	}
	response, err := h.service.ListBills(facade.NewContextWithUserID(r.Context(), userID), userID, request)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *BillHandlersV1) authorized(w http.ResponseWriter, r *http.Request) (string, bool) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: errorBody{Code: "method_not_allowed", Message: "POST is required"}})
		return "", false
	}
	userID, err := h.auth(r)
	if err != nil || userID == "" {
		writeJSON(w, http.StatusUnauthorized, errorResponse{Error: errorBody{Code: "unauthenticated", Message: "authentication is required"}})
		return "", false
	}
	return userID, true
}

func decodeStrictJSON(w http.ResponseWriter, r *http.Request, target any) error {
	contentType := r.Header.Get("Content-Type")
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil || mediaType != "application/json" {
		return fmt.Errorf("%w: Content-Type must be application/json", contract4splitus.ErrInvalidRequest)
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("%w: invalid JSON: %v", contract4splitus.ErrInvalidRequest, err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			err = errors.New("multiple JSON values")
		}
		return fmt.Errorf("%w: trailing JSON: %v", contract4splitus.ErrInvalidRequest, err)
	}
	return nil
}

type errorResponse struct {
	Error errorBody `json:"error"`
}
type errorBody struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable,omitempty"`
}

func writeError(w http.ResponseWriter, err error) {
	status, body := http.StatusInternalServerError, errorBody{Code: "internal", Message: "Splitus could not complete the request"}
	switch {
	case errors.Is(err, contract4splitus.ErrInvalidRequest):
		status, body = http.StatusBadRequest, errorBody{Code: "invalid_request", Message: err.Error()}
	case errors.Is(err, app4splitus.ErrUnauthorized):
		status, body = http.StatusForbidden, errorBody{Code: "forbidden", Message: "current Space access does not allow this operation"}
	case errors.Is(err, app4splitus.ErrNotFound), record.IsNotFound(err):
		status, body = http.StatusNotFound, errorBody{Code: "not_found", Message: "Splitus bill was not found"}
	case errors.Is(err, app4splitus.ErrConflict):
		status, body = http.StatusConflict, errorBody{Code: "conflict", Message: "the bill ID or posting identity conflicts with stored state"}
	case errors.Is(err, app4splitus.ErrProjectionUnavailable):
		status, body = http.StatusBadGateway, errorBody{Code: "provider_failure", Message: "the bill is stored and its Debtus projection can be retried with the same bill ID", Retryable: true}
	}
	writeJSON(w, status, errorResponse{Error: body})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
