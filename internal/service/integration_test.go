package service_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/clock"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/ports"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/service"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/storage/sqlite"
)

type serviceFixture struct {
	ctx        context.Context
	store      *sqlite.Store
	clock      *clock.Fixed
	auth       *service.AuthService
	herds      *service.HerdService
	health     *service.HealthService
	manager    domain.Principal
	vet        domain.Principal
	managerTok string
	vetTok     string
}

func newServiceFixture(t *testing.T) *serviceFixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "service.db"), 2*time.Second)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	fixed := clock.NewFixed(time.Date(2026, 8, 27, 8, 0, 0, 0, time.UTC))
	dependencies := service.Dependencies{Tx: store, Repos: store.Repositories(), Clock: fixed}
	auth := service.NewAuth(dependencies, time.Hour)
	if _, err := auth.SeedUser(ctx, "manager-test", "manager-password-123", domain.RoleManager); err != nil {
		t.Fatalf("seed manager: %v", err)
	}
	if _, err := auth.SeedUser(ctx, "vet-test", "veterinarian-password-123", domain.RoleVeterinarian); err != nil {
		t.Fatalf("seed vet: %v", err)
	}
	managerLogin, err := auth.Login(ctx, "manager-test", "manager-password-123")
	if err != nil {
		t.Fatalf("login manager: %v", err)
	}
	vetLogin, err := auth.Login(ctx, "vet-test", "veterinarian-password-123")
	if err != nil {
		t.Fatalf("login vet: %v", err)
	}
	return &serviceFixture{ctx: ctx, store: store, clock: fixed, auth: auth, herds: service.NewHerd(dependencies), health: service.NewHealth(dependencies), manager: managerLogin.Principal, vet: vetLogin.Principal, managerTok: managerLogin.Token, vetTok: vetLogin.Token}
}

func TestAuthLifecyclePersistsRevocationAndExpiry(t *testing.T) {
	fixture := newServiceFixture(t)
	principal, err := fixture.auth.Authenticate(fixture.ctx, fixture.managerTok)
	if err != nil {
		t.Fatalf("authenticate fresh token: %v", err)
	}
	if principal.UserID != fixture.manager.UserID || principal.Role != domain.RoleManager {
		t.Fatalf("fresh principal = %+v", principal)
	}
	if err := fixture.auth.Logout(fixture.ctx, principal); err != nil {
		t.Fatalf("logout: %v", err)
	}
	if _, err := fixture.auth.Authenticate(fixture.ctx, fixture.managerTok); !errors.Is(err, apperr.ErrUnauthorized) {
		t.Fatalf("authenticate revoked token error = %v, want unauthorized", err)
	}
	login, err := fixture.auth.Login(fixture.ctx, "manager-test", "manager-password-123")
	if err != nil {
		t.Fatalf("second login: %v", err)
	}
	fixture.clock.Advance(time.Hour)
	if _, err := fixture.auth.Authenticate(fixture.ctx, login.Token); !errors.Is(err, apperr.ErrExpired) {
		t.Fatalf("authenticate expired token error = %v, want expired", err)
	}
	deleted, err := fixture.auth.Cleanup(fixture.ctx)
	if err != nil {
		t.Fatalf("cleanup sessions: %v", err)
	}
	if deleted < 2 {
		t.Fatalf("cleanup deleted %d sessions, want at least revoked and expired", deleted)
	}
}

func TestAuthRejectsBadCredentialsAndDuplicateRoleDrift(t *testing.T) {
	fixture := newServiceFixture(t)
	if _, err := fixture.auth.Login(fixture.ctx, "manager-test", "wrong-password"); !errors.Is(err, apperr.ErrUnauthorized) {
		t.Fatalf("bad password error = %v, want unauthorized", err)
	}
	if _, err := fixture.auth.Login(fixture.ctx, "missing", "wrong-password"); !errors.Is(err, apperr.ErrUnauthorized) {
		t.Fatalf("missing user error = %v, want unauthorized", err)
	}
	if _, err := fixture.auth.SeedUser(fixture.ctx, "manager-test", "manager-password-123", domain.RoleManager); err != nil {
		t.Fatalf("idempotent same-role seed: %v", err)
	}
	if _, err := fixture.auth.SeedUser(fixture.ctx, "manager-test", "manager-password-123", domain.RoleVeterinarian); !errors.Is(err, apperr.ErrConflict) {
		t.Fatalf("role drift seed error = %v, want conflict", err)
	}
}

func TestRegisterAnimalIsTransactionalAndIdempotent(t *testing.T) {
	fixture := newServiceFixture(t)
	herd, err := fixture.herds.CreateHerd(fixture.ctx, fixture.manager, "Idempotent Herd", 1)
	if err != nil {
		t.Fatalf("create herd: %v", err)
	}
	command := service.RegisterAnimalCommand{Tag: "IDEM-001", Name: "Hazel", HerdID: herd.ID, BirthDate: fixture.clock.Now().AddDate(-2, 0, 0)}
	first, err := fixture.herds.RegisterAnimal(fixture.ctx, fixture.manager, command, "register-001")
	if err != nil {
		t.Fatalf("register first animal: %v", err)
	}
	replay, err := fixture.herds.RegisterAnimal(fixture.ctx, fixture.manager, command, "register-001")
	if err != nil {
		t.Fatalf("replay registration: %v", err)
	}
	if replay.ID != first.ID || replay.Tag != first.Tag {
		t.Fatalf("replay = %+v, want %+v", replay, first)
	}
	conflicting := command
	conflicting.Tag = "IDEM-002"
	if _, err := fixture.herds.RegisterAnimal(fixture.ctx, fixture.manager, conflicting, "register-001"); !errors.Is(err, apperr.ErrIdempotency) {
		t.Fatalf("conflicting replay error = %v, want idempotency conflict", err)
	}
	if _, err := fixture.herds.RegisterAnimal(fixture.ctx, fixture.manager, conflicting, "register-002"); !errors.Is(err, apperr.ErrCapacity) {
		t.Fatalf("over-capacity registration error = %v, want capacity", err)
	}
	stored, err := fixture.store.Repositories().Herds().ByID(fixture.ctx, herd.ID)
	if err != nil {
		t.Fatalf("read herd: %v", err)
	}
	if stored.Occupancy != 1 {
		t.Fatalf("failed registration changed occupancy to %d", stored.Occupancy)
	}
	animals, total, err := fixture.store.Repositories().Animals().List(fixture.ctx, ports.AnimalFilter{HerdID: herd.ID, Page: ports.Page{Limit: 10}})
	if err != nil {
		t.Fatalf("list animals: %v", err)
	}
	if total != 1 || len(animals) != 1 || animals[0].ID != first.ID {
		t.Fatalf("animals after rollback total=%d items=%+v", total, animals)
	}
}

func TestVeterinarianCannotPerformManagerOperations(t *testing.T) {
	fixture := newServiceFixture(t)
	if _, err := fixture.herds.CreateHerd(fixture.ctx, fixture.vet, "Forbidden Herd", 5); !errors.Is(err, apperr.ErrForbidden) {
		t.Fatalf("vet create herd error = %v, want forbidden", err)
	}
	if _, err := fixture.herds.RegisterAnimal(fixture.ctx, fixture.vet, service.RegisterAnimalCommand{Tag: "NOPE-1", HerdID: 1, BirthDate: fixture.clock.Now().AddDate(-1, 0, 0)}, "forbidden"); !errors.Is(err, apperr.ErrForbidden) {
		t.Fatalf("vet register animal error = %v, want forbidden", err)
	}
}

func TestHealthIsolationTransactionProtectsAnimalAndSlot(t *testing.T) {
	fixture := newServiceFixture(t)
	herd, err := fixture.herds.CreateHerd(fixture.ctx, fixture.manager, "Health Herd", 10)
	if err != nil {
		t.Fatalf("create herd: %v", err)
	}
	animal, err := fixture.herds.RegisterAnimal(fixture.ctx, fixture.manager, service.RegisterAnimalCommand{Tag: "HEALTH-1", Name: "Fern", HerdID: herd.ID, BirthDate: fixture.clock.Now().AddDate(-3, 0, 0)}, "health-animal")
	if err != nil {
		t.Fatalf("register animal: %v", err)
	}
	if _, err := fixture.store.Repositories().Isolation().CreateSlot(fixture.ctx, domain.IsolationSlot{Code: "ISO-01", Version: 1, CreatedAt: fixture.clock.Now(), UpdatedAt: fixture.clock.Now()}); err != nil {
		t.Fatalf("create isolation slot: %v", err)
	}
	healthCase, err := fixture.health.Report(fixture.ctx, fixture.manager, animal.ID, "persistent fever after morning milking", domain.SeverityHigh)
	if err != nil {
		t.Fatalf("report health case: %v", err)
	}
	triaged, err := fixture.health.Triage(fixture.ctx, fixture.vet, healthCase.ID, domain.SeverityHigh)
	if err != nil {
		t.Fatalf("triage health case: %v", err)
	}
	if triaged.AssignedVet == nil || *triaged.AssignedVet != fixture.vet.UserID {
		t.Fatalf("triaged case = %+v", triaged)
	}
	slot, err := fixture.health.AssignIsolation(fixture.ctx, fixture.vet, healthCase.ID)
	if err != nil {
		t.Fatalf("assign isolation: %v", err)
	}
	if slot.AnimalID == nil || *slot.AnimalID != animal.ID {
		t.Fatalf("assigned slot = %+v", slot)
	}
	stored, err := fixture.store.Repositories().Animals().ByID(fixture.ctx, animal.ID)
	if err != nil {
		t.Fatalf("read isolated animal: %v", err)
	}
	if stored.Status != domain.AnimalIsolated {
		t.Fatalf("animal status = %s, want isolated", stored.Status)
	}
	if err := fixture.health.ReleaseIsolation(fixture.ctx, fixture.vet, animal.ID); !errors.Is(err, apperr.ErrConflict) {
		t.Fatalf("release with open case error = %v, want conflict", err)
	}
	occupied, err := fixture.store.Repositories().Isolation().OccupiedByAnimal(fixture.ctx, animal.ID)
	if err != nil || occupied.ID != slot.ID {
		t.Fatalf("failed release lost slot: %+v, %v", occupied, err)
	}
}
