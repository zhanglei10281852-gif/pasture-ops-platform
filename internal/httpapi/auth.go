package httpapi

import (
	"context"
	"net/http"
	"strings"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/service"
)

type principalKey struct{}

func withPrincipal(ctx context.Context, p domain.Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}
func principal(ctx context.Context) (domain.Principal, error) {
	p, ok := ctx.Value(principalKey{}).(domain.Principal)
	if !ok || p.UserID <= 0 {
		return domain.Principal{}, apperr.Wrap(apperr.ErrUnauthorized, "httpapi.principal", "authentication required", nil)
	}
	return p, nil
}

func authentication(auth *service.AuthService, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := strings.TrimSpace(r.Header.Get("Authorization"))
		if !strings.HasPrefix(header, "Bearer ") {
			writeError(w, r, apperr.Wrap(apperr.ErrUnauthorized, "httpapi.authentication", "bearer token required", nil))
			return
		}
		p, err := auth.Authenticate(r.Context(), strings.TrimSpace(strings.TrimPrefix(header, "Bearer ")))
		if err != nil {
			writeError(w, r, err)
			return
		}
		next.ServeHTTP(w, r.WithContext(withPrincipal(r.Context(), p)))
	})
}

func login(auth *service.AuthService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, r, err)
			return
		}
		result, err := auth.Login(r.Context(), input.Username, input.Password)
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, result)
	}
}
func logout(auth *service.AuthService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, err := principal(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		if err := auth.Logout(r.Context(), p); err != nil {
			writeError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
func me() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, err := principal(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, p)
	}
}
