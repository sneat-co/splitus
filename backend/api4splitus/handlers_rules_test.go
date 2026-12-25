package api4splitus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/dal-go/record"
	"github.com/sneat-co/sneat-ext-contracts/splitus/contract4splitus"
	"github.com/sneat-co/splitus/backend/app4splitus"
	"github.com/sneat-co/splitus/backend/models4splitus"
)

func signedIn(*http.Request) (string, error) { return "user-1", nil }

// apiRoutes registers all routes of the module over the given services.
func apiRoutes(t *testing.T, bills contract4splitus.BillServiceV1, legacy app4splitus.CompatibilityApplication, auth AuthenticatedUserID) map[string]http.HandlerFunc {
	t.Helper()
	routes := map[string]http.HandlerFunc{}
	register := func(method, path string, handler http.HandlerFunc) { routes[method+" "+path] = handler }
	if err := RegisterHTTPRoutes(register, bills, auth); err != nil {
		t.Fatal(err)
	}
	handlers, err := NewCompatibilityHandlers(legacy, auth)
	if err != nil {
		t.Fatal(err)
	}
	if err = handlers.Register(register); err != nil {
		t.Fatal(err)
	}
	if len(routes) != 8 {
		t.Fatalf("registered %d routes, want 8", len(routes))
	}
	return routes
}

const (
	jsonBody = "application/json"
	formBody = "application/x-www-form-urlencoded"
)

func serve(handler http.HandlerFunc, method, target, contentType, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	request.Header.Set("Content-Type", contentType)
	response := httptest.NewRecorder()
	handler(response, request)
	return response
}

func errorOf(t *testing.T, response *httptest.ResponseRecorder) errorBody {
	t.Helper()
	var envelope errorResponse
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("body %q: %v", response.Body.String(), err)
	}
	return envelope.Error
}

func TestHandlersRequireTheirPorts(t *testing.T) {
	t.Parallel()
	register := func(string, string, http.HandlerFunc) {}
	_, noApplication := NewCompatibilityHandlers(nil, signedIn)
	_, noAuth := NewCompatibilityHandlers(&testCompatibilityApplication{}, nil)
	for want, err := range map[string]error{
		"compatibility application":            noApplication,
		"authenticated-user extractor":         noAuth,
		"compatibility route registrar":        (*CompatibilityHandlers)(nil).Register(register),
		"bill service":                         RegisterHTTPRoutes(register, nil, signedIn),
		"trusted authenticated-user extractor": RegisterHTTPRoutes(register, &billServiceSpy{}, nil),
		"bill route registrar":                 RegisterHTTPRoutes(nil, &billServiceSpy{}, signedIn),
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v, want %q", err, want)
		}
	}
}

func TestEveryRouteRequiresItsMethodAndAnAuthenticatedUser(t *testing.T) {
	t.Parallel()
	anonymous := func(*http.Request) (string, error) { return "", nil }
	expired := func(*http.Request) (string, error) { return "user-1", errors.New("expired") }
	for name, auth := range map[string]AuthenticatedUserID{"anonymous": anonymous, "expired": expired} {
		// No service is called: a nil interface method would panic.
		for route, handler := range apiRoutes(t, struct{ contract4splitus.BillServiceV1 }{&billServiceSpy{}}, struct {
			app4splitus.CompatibilityApplication
		}{}, auth) {
			method, path, _ := strings.Cut(route, " ")
			if response := serve(handler, method, path, jsonBody, "{}"); response.Code != http.StatusUnauthorized || errorOf(t, response).Code != "unauthenticated" {
				t.Errorf("%s %s: status = %d, body = %s", name, route, response.Code, response.Body)
			}
			response := serve(handler, http.MethodDelete, path, jsonBody, "{}")
			if response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != method || errorOf(t, response).Message != method+" is required" {
				t.Errorf("%s: status = %d, body = %s", route, response.Code, response.Body)
			}
		}
	}
}

func TestBillRoutesCallTheirCommand(t *testing.T) {
	t.Parallel()
	spy := &billServiceSpy{}
	routes := apiRoutes(t, spy, &testCompatibilityApplication{}, signedIn)
	for path, method := range map[string]string{CreateBillV1Path: "create", GetBillV1Path: "get", ListBillsV1Path: "list"} {
		response := serve(routes[http.MethodPost+" "+path], http.MethodPost, path, "application/json; charset=utf-8", "{}")
		if response.Code != http.StatusOK || spy.method != method || spy.userID != "user-1" || response.Header().Get("Content-Type") != "application/json" {
			t.Errorf("%s: status = %d, called %s as %s", path, response.Code, spy.method, spy.userID)
		}
	}
}

func TestStrictJSONRejectsAmbiguousBodies(t *testing.T) {
	t.Parallel()
	routes := apiRoutes(t, &billServiceSpy{}, &testCompatibilityApplication{}, signedIn)
	for name, tc := range map[string]struct{ contentType, body, want string }{
		"media type":    {"text/plain", "{}", "Content-Type must be application/json"},
		"not JSON":      {jsonBody, "bill", "invalid JSON"},
		"two values":    {jsonBody, "{} {}", "multiple JSON values"},
		"trailing text": {jsonBody, "{} x", "trailing JSON"},
		"too large":     {jsonBody, `{"billID":"` + strings.Repeat("x", maxRequestBytes) + `"}`, "too large"},
	} {
		for _, path := range []string{GetBillV1Path, LegacyCreateSplitPath} {
			response := serve(routes[http.MethodPost+" "+path], http.MethodPost, path, tc.contentType, tc.body)
			if body := errorOf(t, response); response.Code != http.StatusBadRequest || body.Code != "invalid_request" || !strings.Contains(body.Message, tc.want) {
				t.Errorf("%s %s: status = %d, error = %+v, want %q", name, path, response.Code, body, tc.want)
			}
		}
	}
}

func TestLegacyBillFormIsValidated(t *testing.T) {
	t.Parallel()
	application := &testCompatibilityApplication{}
	handler := apiRoutes(t, &billServiceSpy{}, application, signedIn)[http.MethodPost+" "+LegacyCreateBillPath]
	for name, tc := range map[string]struct{ body, want string }{
		"form":            {"amount=%zz", "invalid legacy form"},
		"amount":          {url.Values{"amount": {"1,50"}, "members": {"[]"}}.Encode(), "invalid legacy amount"},
		"negative amount": {url.Values{"amount": {"-1.50"}, "members": {"[]"}}.Encode(), "invalid legacy amount"},
		// Was accepted as 0.95.
		"signed fraction": {url.Values{"amount": {"1.-5"}, "members": {"[]"}}.Encode(), "invalid legacy amount"},
		"members":         {url.Values{"amount": {"1.50"}}.Encode(), "invalid legacy members"},
	} {
		response := serve(handler, http.MethodPost, LegacyCreateBillPath, formBody, tc.body)
		if body := errorOf(t, response); response.Code != http.StatusBadRequest || !strings.Contains(body.Message, tc.want) {
			t.Errorf("%s: status = %d, error = %+v", name, response.Code, body)
		}
	}
	if application.createUserID != "" {
		t.Fatal("an invalid form reached the application")
	}
}

type failingLegacyApplication struct {
	app4splitus.CompatibilityApplication
	err error
}

func (a failingLegacyApplication) ReadLegacyBill(context.Context, string, string) (models4splitus.BotBillReadModel, error) {
	return models4splitus.BotBillReadModel{}, a.err
}

func TestServiceErrorsHaveStableStatusesAndHideDetails(t *testing.T) {
	t.Parallel()
	const secret = "internal detail"
	for name, tc := range map[string]struct {
		err       error
		status    int
		code      string
		message   string
		retryable bool
	}{
		"invalid":        {contract4splitus.ErrInvalidRequest, http.StatusBadRequest, "invalid_request", secret, false},
		"unauthorized":   {app4splitus.ErrUnauthorized, http.StatusForbidden, "forbidden", "current Space access", false},
		"no bill":        {app4splitus.ErrNotFound, http.StatusNotFound, "not_found", "was not found", false},
		"no record":      {record.ErrRecordNotFound, http.StatusNotFound, "not_found", "was not found", false},
		"conflict":       {app4splitus.ErrConflict, http.StatusConflict, "conflict", "conflicts with stored state", false},
		"Debtus is down": {app4splitus.ErrProjectionUnavailable, http.StatusBadGateway, "provider_failure", "can be retried", true},
		"other":          {errors.New("other"), http.StatusInternalServerError, "internal", "could not complete", false},
	} {
		application := failingLegacyApplication{err: fmt.Errorf("%w: %s", tc.err, secret)}
		handler := apiRoutes(t, &billServiceSpy{}, application, signedIn)[http.MethodGet+" "+LegacyGetBillPath]
		response := serve(handler, http.MethodGet, LegacyGetBillPath+"?id=bill-1", "", "")
		body := errorOf(t, response)
		if response.Code != tc.status || body.Code != tc.code || body.Retryable != tc.retryable || !strings.Contains(body.Message, tc.message) {
			t.Errorf("%s: status = %d, error = %+v", name, response.Code, body)
		}
		if tc.message != secret && strings.Contains(body.Message, secret) {
			t.Errorf("%s: response reveals %q", name, body.Message)
		}
	}
}

type legacySplitSpy struct {
	testCompatibilityApplication
	split app4splitus.LegacyCreateSplitRequest
}

func (a *legacySplitSpy) CreateLegacySplit(_ context.Context, _ string, request app4splitus.LegacyCreateSplitRequest) (app4splitus.LegacyCreateSplitResponse, error) {
	a.split = request
	return app4splitus.LegacyCreateSplitResponse{ID: "split-1"}, nil
}

func (*legacySplitSpy) ReadLegacyBill(context.Context, string, string) (models4splitus.BotBillReadModel, error) {
	return models4splitus.BotBillReadModel{Ref: models4splitus.BillRef{BillID: "bill-1"}, Title: "Power", Currency: "EUR", TotalMinor: 1234, Members: []models4splitus.BotBillMember{{UserID: "user-1", PaidMinor: 1234, OwesMinor: 600, Shares: 1}, {ContactID: "contact-2", OwesMinor: 634, Adjustment: 5}}}, nil
}

func TestLegacySplitUsesTheClientsIdempotencyKeyOrARandomOne(t *testing.T) {
	t.Parallel()
	spy := &legacySplitSpy{}
	handler := apiRoutes(t, &billServiceSpy{}, spy, signedIn)[http.MethodPost+" "+LegacyCreateSplitPath]
	operation := func(header, value string) string {
		request := httptest.NewRequest(http.MethodPost, LegacyCreateSplitPath, strings.NewReader(`{"spaceID":"space1","amount":"10.01"}`))
		request.Header.Set("Content-Type", jsonBody)
		request.Header.Set(header, value)
		response := httptest.NewRecorder()
		handler(response, request)
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"id":"split-1"`) || spy.split.SpaceID != "space1" || spy.split.Amount != "10.01" {
			t.Fatalf("status = %d, body = %s, request = %+v", response.Code, response.Body, spy.split)
		}
		return spy.split.OperationID
	}
	if got := operation(idempotencyKeyHeader, " key-1 "); got != "key-1" {
		t.Errorf("operation = %q", got)
	}
	if got := operation("X-Request-ID", "request-1"); got != "request-1" {
		t.Errorf("operation = %q", got)
	}
	first, second := operation(idempotencyKeyHeader, " "), operation(idempotencyKeyHeader, "")
	if first == second || !strings.HasPrefix(first, "legacy-http-") || len(first) != len("legacy-http-")+32 {
		t.Errorf("generated operations = %q, %q", first, second)
	}
}

func TestLegacyBillResponseKeepsTheRetainedShape(t *testing.T) {
	t.Parallel()
	handler := apiRoutes(t, &billServiceSpy{}, &legacySplitSpy{}, signedIn)[http.MethodGet+" "+LegacyGetBillPath]
	response := serve(handler, http.MethodGet, LegacyGetBillPath+"?id=bill-1", "", "")
	const want = `{"BillEntry":{"ID":"bill-1","Name":"Power","Amount":{"Currency":"EUR","Value":1234},"Members":[{"UserID":"user-1","Amount":600,"Paid":1234,"Share":1},{"ContactID":"contact-2","Amount":634,"Adjustment":5}]}}`
	if got := strings.TrimSpace(response.Body.String()); response.Code != http.StatusOK || got != want {
		t.Fatalf("status = %d, body = %s, want %s", response.Code, got, want)
	}
}
