package api4splitus

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/sneat-co/splitus/backend/app4splitus"
	"github.com/sneat-co/splitus/backend/models4splitus"
)

type testCompatibilityApplication struct {
	createUserID     string
	create           app4splitus.LegacyCreateBillRequest
	readUserID       string
	readBillID       string
	readSplitSpaceID string
	readSplitBillID  string
	listSplitSpaceID string
}

func (a *testCompatibilityApplication) CreateLegacyBill(_ context.Context, userID string, request app4splitus.LegacyCreateBillRequest) (models4splitus.BotBillReadModel, error) {
	a.createUserID, a.create = userID, request
	return models4splitus.BotBillReadModel{Ref: models4splitus.BillRef{SpaceID: request.SpaceID, BillID: request.BillID}}, nil
}

func (a *testCompatibilityApplication) ReadLegacyBill(_ context.Context, userID, billID string) (models4splitus.BotBillReadModel, error) {
	a.readUserID, a.readBillID = userID, billID
	return models4splitus.BotBillReadModel{Ref: models4splitus.BillRef{SpaceID: "space-1", BillID: billID}}, nil
}

func (*testCompatibilityApplication) CreateLegacySplit(context.Context, string, app4splitus.LegacyCreateSplitRequest) (app4splitus.LegacyCreateSplitResponse, error) {
	return app4splitus.LegacyCreateSplitResponse{}, nil
}

func (a *testCompatibilityApplication) ReadLegacySplit(_ context.Context, _ string, spaceID, billID string) (app4splitus.LegacySplitReadModel, error) {
	a.readSplitSpaceID, a.readSplitBillID = spaceID, billID
	return app4splitus.LegacySplitReadModel{ID: billID}, nil
}

func (a *testCompatibilityApplication) ListLegacySplits(_ context.Context, _ string, spaceID string) ([]app4splitus.LegacySplitSummary, error) {
	a.listSplitSpaceID = spaceID
	return []app4splitus.LegacySplitSummary{{ID: "bill-1"}}, nil
}

func TestCompatibilityHandlersRegisterAndForwardLegacyBillAliases(t *testing.T) {
	application := &testCompatibilityApplication{}
	handlers, err := NewCompatibilityHandlers(application, func(*http.Request) (string, error) { return "user-1", nil })
	if err != nil {
		t.Fatal(err)
	}
	routes := map[string]http.HandlerFunc{}
	if err = handlers.Register(func(method, path string, handler http.HandlerFunc) { routes[method+" "+path] = handler }); err != nil {
		t.Fatal(err)
	}
	wantRoutes := []string{
		http.MethodPost + " " + LegacyCreateBillPath,
		http.MethodGet + " " + LegacyGetBillPath,
		http.MethodPost + " " + LegacyCreateSplitPath,
		http.MethodGet + " " + LegacyGetSplitPath,
		http.MethodGet + " " + LegacyListSplitsPath,
	}
	for _, route := range wantRoutes {
		if routes[route] == nil {
			t.Fatalf("route %q was not registered", route)
		}
	}
	form := url.Values{
		"spaceID": {"space-1"}, "billID": {"bill-1"}, "name": {"Power"}, "currency": {"eur"}, "amount": {"12.34"}, "split": {"shares"},
		"members": {`[{"UserID":"user-1","Amount":1234,"Paid":1234,"Share":1}]`},
	}
	request := httptest.NewRequest(http.MethodPost, LegacyCreateBillPath, strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set(idempotencyKeyHeader, "operation-1")
	response := httptest.NewRecorder()
	routes[http.MethodPost+" "+LegacyCreateBillPath](response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("create status = %d, body = %s", response.Code, response.Body.String())
	}
	if application.createUserID != "user-1" || application.create.OperationID != "operation-1" || application.create.TotalMinor != 1234 || application.create.Currency != "EUR" || len(application.create.Members) != 1 {
		t.Fatalf("forwarded create = user:%q request:%+v", application.createUserID, application.create)
	}
	request = httptest.NewRequest(http.MethodGet, LegacyGetBillPath+"?id=bill-1", nil)
	response = httptest.NewRecorder()
	routes[http.MethodGet+" "+LegacyGetBillPath](response, request)
	if response.Code != http.StatusOK || application.readUserID != "user-1" || application.readBillID != "bill-1" {
		t.Fatalf("forwarded read = status:%d user:%q bill:%q", response.Code, application.readUserID, application.readBillID)
	}
	request = httptest.NewRequest(http.MethodGet, LegacyGetSplitPath+"?spaceID=space-1&id=bill-1", nil)
	response = httptest.NewRecorder()
	routes[http.MethodGet+" "+LegacyGetSplitPath](response, request)
	if response.Code != http.StatusOK || application.readSplitSpaceID != "space-1" || application.readSplitBillID != "bill-1" {
		t.Fatalf("forwarded split read = status:%d space:%q bill:%q", response.Code, application.readSplitSpaceID, application.readSplitBillID)
	}
	request = httptest.NewRequest(http.MethodGet, LegacyListSplitsPath+"?spaceID=space-1", nil)
	response = httptest.NewRecorder()
	routes[http.MethodGet+" "+LegacyListSplitsPath](response, request)
	if response.Code != http.StatusOK || application.listSplitSpaceID != "space-1" || !strings.Contains(response.Body.String(), `"splits"`) {
		t.Fatalf("forwarded split list = status:%d space:%q body:%s", response.Code, application.listSplitSpaceID, response.Body.String())
	}
}
