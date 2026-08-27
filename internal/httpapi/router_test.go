package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/clock"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/httpapi"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/service"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/storage/sqlite"
)

type apiFixture struct {
	handler      http.Handler
	managerToken string
	vetToken     string
}

func newAPIFixture(t *testing.T) apiFixture {
	t.Helper()
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "http.db"), time.Second)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	source := clock.NewFixed(time.Date(2026, 8, 27, 8, 0, 0, 0, time.UTC))
	dependencies := service.Dependencies{Tx: store, Repos: store.Repositories(), Clock: source}
	auth := service.NewAuth(dependencies, time.Hour)
	_, _ = auth.SeedUser(ctx, "manager-api", "manager-api-password", domain.RoleManager)
	_, _ = auth.SeedUser(ctx, "vet-api", "veterinarian-api-password", domain.RoleVeterinarian)
	manager, err := auth.Login(ctx, "manager-api", "manager-api-password")
	if err != nil {
		t.Fatalf("login manager: %v", err)
	}
	vet, err := auth.Login(ctx, "vet-api", "veterinarian-api-password")
	if err != nil {
		t.Fatalf("login vet: %v", err)
	}
	services := httpapi.Services{Auth: auth, Herd: service.NewHerd(dependencies), Feed: service.NewFeed(dependencies), Milking: service.NewMilking(dependencies), Health: service.NewHealth(dependencies), Queries: service.NewQueries(dependencies)}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return apiFixture{handler: httpapi.Router(logger, store, services), managerToken: manager.Token, vetToken: vet.Token}
}

func perform(t *testing.T, handler http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal request: %v", err)
		}
		reader = bytes.NewReader(payload)
	}
	request := httptest.NewRequest(method, path, reader)
	request.Header.Set("Content-Type", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func TestHealthAndReadinessArePublicAndProbeDatabase(t *testing.T) {
	fixture := newAPIFixture(t)
	for _, path := range []string{"/healthz", "/readyz"} {
		response := perform(t, fixture.handler, http.MethodGet, path, "", nil)
		if response.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d body=%s", path, response.Code, response.Body.String())
		}
		if requestID := response.Header().Get("X-Request-ID"); requestID == "" {
			t.Fatalf("GET %s missing request ID", path)
		}
	}
}

func TestHTTPAuthenticationAuthorizationAndLogout(t *testing.T) {
	fixture := newAPIFixture(t)
	unauthorized := perform(t, fixture.handler, http.MethodGet, "/api/v1/auth/me", "", nil)
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized me status=%d body=%s", unauthorized.Code, unauthorized.Body.String())
	}
	managerMe := perform(t, fixture.handler, http.MethodGet, "/api/v1/auth/me", fixture.managerToken, nil)
	if managerMe.Code != http.StatusOK {
		t.Fatalf("manager me status=%d body=%s", managerMe.Code, managerMe.Body.String())
	}
	created := perform(t, fixture.handler, http.MethodPost, "/api/v1/herds", fixture.managerToken, map[string]any{"name": "HTTP Herd", "capacity": 12})
	if created.Code != http.StatusCreated {
		t.Fatalf("manager create herd status=%d body=%s", created.Code, created.Body.String())
	}
	forbidden := perform(t, fixture.handler, http.MethodPost, "/api/v1/herds", fixture.vetToken, map[string]any{"name": "Vet Herd", "capacity": 12})
	if forbidden.Code != http.StatusForbidden {
		t.Fatalf("vet create herd status=%d body=%s", forbidden.Code, forbidden.Body.String())
	}
	logout := perform(t, fixture.handler, http.MethodPost, "/api/v1/auth/logout", fixture.managerToken, nil)
	if logout.Code != http.StatusNoContent {
		t.Fatalf("logout status=%d body=%s", logout.Code, logout.Body.String())
	}
	revoked := perform(t, fixture.handler, http.MethodGet, "/api/v1/auth/me", fixture.managerToken, nil)
	if revoked.Code != http.StatusUnauthorized {
		t.Fatalf("revoked me status=%d body=%s", revoked.Code, revoked.Body.String())
	}
}

func TestLoginAndValidationReturnStableErrorEnvelope(t *testing.T) {
	fixture := newAPIFixture(t)
	login := perform(t, fixture.handler, http.MethodPost, "/api/v1/auth/login", "", map[string]any{"username": "manager-api", "password": "manager-api-password"})
	if login.Code != http.StatusCreated {
		t.Fatalf("login status=%d body=%s", login.Code, login.Body.String())
	}
	var result struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(login.Body.Bytes(), &result); err != nil || result.Token == "" {
		t.Fatalf("login response = %s error=%v", login.Body.String(), err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/herds", bytes.NewBufferString(`{"name":"x","capacity":1,"unknown":true}`))
	request.Header.Set("Authorization", "Bearer "+result.Token)
	request.Header.Set("X-Request-ID", "caller-request-id")
	recorder := httptest.NewRecorder()
	fixture.handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid JSON status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var envelope struct {
		Error struct {
			Code      string `json:"code"`
			RequestID string `json:"request_id"`
		} `json:"error"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode error envelope: %v", err)
	}
	if envelope.Error.Code != "invalid_request" || envelope.Error.RequestID != "caller-request-id" {
		t.Fatalf("error envelope = %+v", envelope)
	}
}
