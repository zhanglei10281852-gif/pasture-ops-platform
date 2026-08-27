package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
)

type cachedAuthenticator interface {
	AuthenticateCached(context.Context, string) (domain.Principal, error)
}

func TestLogoutInvalidatesPreviouslyAuthenticatedToken(t *testing.T) {
	fixture := newServiceFixture(t)
	var authenticate func(string) (domain.Principal, error)
	if cached, ok := any(fixture.auth).(cachedAuthenticator); ok {
		authenticate = func(token string) (domain.Principal, error) { return cached.AuthenticateCached(fixture.ctx, token) }
	} else {
		authenticate = func(token string) (domain.Principal, error) { return fixture.auth.Authenticate(fixture.ctx, token) }
	}
	principal, err := authenticate(fixture.managerTok)
	if err != nil {
		t.Fatalf("authenticate before logout: %v", err)
	}
	if err := fixture.auth.Logout(fixture.ctx, principal); err != nil {
		t.Fatalf("logout: %v", err)
	}
	if _, err := authenticate(fixture.managerTok); err == nil {
		t.Fatalf("revoked token remained accepted by the same service instance")
	} else if !errors.Is(err, apperr.ErrUnauthorized) {
		t.Fatalf("same-instance revoked token error = %v, want unauthorized", err)
	}
	control := newServiceFixture(t)
	if _, err := control.auth.Authenticate(control.ctx, fixture.managerTok); !errors.Is(err, apperr.ErrUnauthorized) {
		t.Fatalf("fresh service revoked token error = %v, want unauthorized", err)
	}
}
