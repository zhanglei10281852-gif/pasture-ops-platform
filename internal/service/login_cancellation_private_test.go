package service_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/clock"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/ports"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/service"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/storage/sqlite"
)

type cancelAfterUserLookupRepository struct {
	ports.UserRepository
	cancel context.CancelFunc
}

func (r cancelAfterUserLookupRepository) ByUsername(ctx context.Context, username string) (domain.User, error) {
	user, err := r.UserRepository.ByUsername(ctx, username)
	if err == nil {
		r.cancel()
	}
	return user, err
}

type cancelAfterUserLookupTx struct {
	ports.Tx
	cancel context.CancelFunc
}

func (tx cancelAfterUserLookupTx) Users() ports.UserRepository {
	return cancelAfterUserLookupRepository{UserRepository: tx.Tx.Users(), cancel: tx.cancel}
}

func TestCanceledLoginDoesNotIssueUsableSession(t *testing.T) {
	ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(stop)
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "canceled-login.db"), 2*time.Second)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	fixed := clock.NewFixed(time.Date(2026, 8, 27, 22, 0, 0, 0, time.UTC))
	baseDependencies := service.Dependencies{Tx: store, Repos: store.Repositories(), Clock: fixed}
	baseAuth := service.NewAuth(baseDependencies, time.Hour)
	if _, err := baseAuth.SeedUser(ctx, "night-manager", "manager-password-123", domain.RoleManager); err != nil {
		t.Fatalf("seed manager: %v", err)
	}

	loginCtx, cancelLogin := context.WithCancel(ctx)
	cancelingDependencies := service.Dependencies{
		Tx:    store,
		Repos: cancelAfterUserLookupTx{Tx: store.Repositories(), cancel: cancelLogin},
		Clock: fixed,
	}
	canceled, err := service.NewAuth(cancelingDependencies, time.Hour).Login(loginCtx, "night-manager", "manager-password-123")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled login error = %v, want context.Canceled; result = %+v", err, canceled)
	}
	if canceled.Token != "" || canceled.Principal.SessionID != 0 {
		t.Fatalf("canceled login returned usable credentials: %+v", canceled)
	}

	fixed.Advance(2 * time.Hour)
	deleted, err := baseAuth.Cleanup(ctx)
	if err != nil {
		t.Fatalf("clean expired sessions: %v", err)
	}
	if deleted != 0 {
		t.Fatalf("canceled login persisted %d hidden session(s)", deleted)
	}

	normal, err := baseAuth.Login(ctx, "night-manager", "manager-password-123")
	if err != nil {
		t.Fatalf("uncanceled login: %v", err)
	}
	principal, err := baseAuth.Authenticate(ctx, normal.Token)
	if err != nil {
		t.Fatalf("authenticate uncanceled token: %v", err)
	}
	if principal.UserID != normal.Principal.UserID || principal.Role != domain.RoleManager {
		t.Fatalf("authenticated principal = %+v, want %+v", principal, normal.Principal)
	}
}
