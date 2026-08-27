package middleware_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/middleware"
)

func TestRecoveredPanicDoesNotLeakIntoNextResponse(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	calls := 0
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		if calls == 1 {
			panic("injected handler failure")
		}
		w.Header().Set("X-Response-Kind", "fresh")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"status":"created"}`))
	})
	recovered := middleware.Recover(logger, next)

	first := httptest.NewRecorder()
	recovered.ServeHTTP(first, httptest.NewRequest(http.MethodPost, "/api/v1/health-cases", nil))
	if first.Code != http.StatusInternalServerError || !strings.Contains(first.Body.String(), "internal server error") {
		t.Fatalf("panic response status=%d body=%q, want isolated 500", first.Code, first.Body.String())
	}
	second := httptest.NewRecorder()
	recovered.ServeHTTP(second, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if second.Code != http.StatusCreated || second.Header().Get("X-Response-Kind") != "fresh" || second.Body.String() != `{"status":"created"}` || strings.Contains(second.Body.String(), "internal server error") {
		t.Fatalf("response state leaked after panic: status=%d header=%q body=%q", second.Code, second.Header().Get("X-Response-Kind"), second.Body.String())
	}

	fresh := middleware.Recover(logger, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	control := httptest.NewRecorder()
	fresh.ServeHTTP(control, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if control.Code != http.StatusNoContent || control.Body.Len() != 0 {
		t.Fatalf("fresh recovery chain response status=%d body=%q, want clean 204", control.Code, control.Body.String())
	}
}
