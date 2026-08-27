package service_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/clock"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/service"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/storage/sqlite"
)

func TestMilkingPlanRefreshesEligibilityAfterHealthChange(t *testing.T) {
	ctx := context.Background()
	databasePath := filepath.Join(t.TempDir(), "milking-eligibility.db")
	store, err := sqlite.Open(ctx, databasePath, 2*time.Second)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	source := clock.NewFixed(time.Date(2026, 8, 27, 6, 0, 0, 0, time.UTC))
	dependencies := service.Dependencies{Tx: store, Repos: store.Repositories(), Clock: source}
	auth := service.NewAuth(dependencies, time.Hour)
	if _, err := auth.SeedUser(ctx, "milking-manager", "milking-manager-pass", domain.RoleManager); err != nil {
		t.Fatalf("seed manager: %v", err)
	}
	login, err := auth.Login(ctx, "milking-manager", "milking-manager-pass")
	if err != nil {
		t.Fatalf("login manager: %v", err)
	}
	herds := service.NewHerd(dependencies)
	health := service.NewHealth(dependencies)
	milking := service.NewMilking(dependencies)
	herd, err := herds.CreateHerd(ctx, login.Principal, "Eligibility Herd", 4)
	if err != nil {
		t.Fatalf("create herd: %v", err)
	}
	animal, err := herds.RegisterAnimal(ctx, login.Principal, service.RegisterAnimalCommand{
		Tag: "MILK-014", Name: "Juniper", HerdID: herd.ID, BirthDate: source.Now().AddDate(-3, 0, 0),
	}, "milking-register-014")
	if err != nil {
		t.Fatalf("register animal: %v", err)
	}
	if _, err := herds.OpenLactation(ctx, login.Principal, animal.ID, source.Now().AddDate(0, -3, 0)); err != nil {
		t.Fatalf("open lactation: %v", err)
	}
	morning, err := milking.Plan(ctx, login.Principal, herd.ID, "morning-014")
	if err != nil {
		t.Fatalf("plan morning batch: %v", err)
	}
	if morning.ExpectedAnimals != 1 {
		t.Fatalf("morning expected animals=%d, want 1", morning.ExpectedAnimals)
	}
	healthCase, err := health.Report(ctx, login.Principal, animal.ID, "high fever detected before afternoon milking", domain.SeverityHigh)
	if err != nil {
		t.Fatalf("report high-severity case: %v", err)
	}
	storedCase, err := store.Repositories().Health().CaseByID(ctx, healthCase.ID)
	if err != nil {
		t.Fatalf("read persisted health case: %v", err)
	}
	eligible, err := store.Repositories().Animals().EligibleForMilking(ctx, herd.ID)
	if err != nil {
		t.Fatalf("query current eligibility: %v", err)
	}

	afternoon, afternoonErr := milking.Plan(ctx, login.Principal, herd.ID, "afternoon-014")
	restarted := service.NewMilking(dependencies)
	_, restartErr := restarted.Plan(ctx, login.Principal, herd.ID, "restart-control-014")
	raw, err := sql.Open("sqlite", "file:"+filepath.ToSlash(databasePath))
	if err != nil {
		t.Fatalf("open inspection connection: %v", err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	var batches int
	if err := raw.QueryRowContext(ctx, `SELECT COUNT(*) FROM milking_batches WHERE herd_id=?`, herd.ID).Scan(&batches); err != nil {
		t.Fatalf("count milking batches: %v", err)
	}
	if afternoonErr == nil || !errors.Is(afternoonErr, apperr.ErrConflict) || !errors.Is(restartErr, apperr.ErrConflict) || storedCase.Severity != domain.SeverityHigh || len(eligible) != 0 || batches != 1 {
		t.Fatalf("stale eligibility survived health change: afternoon=%+v error=%v restart_error=%v case=%s eligible=%d batches=%d", afternoon, afternoonErr, restartErr, storedCase.Severity, len(eligible), batches)
	}
}
