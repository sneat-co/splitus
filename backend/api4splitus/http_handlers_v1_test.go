package api4splitus

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sneat-co/sneat-ext-contracts/splitus/contract4splitus"
	"github.com/sneat-co/sneat-go-core/facade"
)

type billServiceSpy struct {
	method string
	userID string
}

func (s *billServiceSpy) CreateBill(ctx context.Context, userID string, _ contract4splitus.CreateBillV1Request) (contract4splitus.CreateBillV1Response, error) {
	s.method, s.userID = "create", userID
	if facade.GetUserContext(ctx).GetUserID() != userID {
		panic("trusted user was not bound to context")
	}
	return contract4splitus.CreateBillV1Response{}, nil
}
func (s *billServiceSpy) GetBill(ctx context.Context, userID string, _ contract4splitus.GetBillV1Request) (contract4splitus.GetBillV1Response, error) {
	s.method, s.userID = "get", userID
	if facade.GetUserContext(ctx).GetUserID() != userID {
		panic("trusted user was not bound to context")
	}
	return contract4splitus.GetBillV1Response{}, nil
}
func (s *billServiceSpy) ListBills(ctx context.Context, userID string, _ contract4splitus.ListBillsV1Request) (contract4splitus.ListBillsV1Response, error) {
	s.method, s.userID = "list", userID
	if facade.GetUserContext(ctx).GetUserID() != userID {
		panic("trusted user was not bound to context")
	}
	return contract4splitus.ListBillsV1Response{}, nil
}

func TestBillHandlersV1RegisterExactRoutes(t *testing.T) {
	spy := &billServiceSpy{}
	handlers, err := NewBillHandlersV1(spy, func(*http.Request) (string, error) { return "user-1", nil })
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	if err := handlers.Register(func(method, path string, _ http.HandlerFunc) { got[path] = method }); err != nil {
		t.Fatal(err)
	}
	want := []string{CreateBillV1Path, GetBillV1Path, ListBillsV1Path}
	if len(got) != len(want) {
		t.Fatalf("registered %d routes", len(got))
	}
	for _, path := range want {
		if got[path] != http.MethodPost {
			t.Errorf("%s = %q", path, got[path])
		}
	}
}

func TestBillHandlersV1StrictJSONAndTrustedContext(t *testing.T) {
	spy := &billServiceSpy{}
	handlers, err := NewBillHandlersV1(spy, func(*http.Request) (string, error) { return "trusted-user", nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Run("rejects unknown field", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, GetBillV1Path, strings.NewReader(`{"contractVersion":1,"spaceID":"space_1","billID":"bill-1","extra":true}`))
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		handlers.GetBill(response, req)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
		}
		if spy.method != "" {
			t.Fatal("invalid JSON reached service")
		}
		var envelope map[string]any
		if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("binds auth extractor result", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, GetBillV1Path, strings.NewReader(`{"contractVersion":1,"spaceID":"space_1","billID":"bill-1"}`))
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		handlers.GetBill(response, req)
		if response.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
		}
		if spy.method != "get" || spy.userID != "trusted-user" {
			t.Fatalf("service call = %s/%s", spy.method, spy.userID)
		}
	})
}
