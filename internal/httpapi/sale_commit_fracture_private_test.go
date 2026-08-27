package httpapi_test

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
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
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/ports"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/service"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/storage/sqlite"
)

func TestSaleFailureDoesNotCommitStateWithoutEvidence(t *testing.T) {
	ctx := context.Background()
	databasePath := filepath.Join(t.TempDir(), "sale.db")
	store, err := sqlite.Open(ctx, databasePath, 2*time.Second)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	source := clock.NewFixed(time.Date(2026, 8, 27, 8, 0, 0, 0, time.UTC))
	dependencies := service.Dependencies{Tx: store, Repos: store.Repositories(), Clock: source}
	auth := service.NewAuth(dependencies, time.Hour)
	if _, err := auth.SeedUser(ctx, "sale-manager", "sale-manager-password", domain.RoleManager); err != nil {
		t.Fatalf("seed manager: %v", err)
	}
	login, err := auth.Login(ctx, "sale-manager", "sale-manager-password")
	if err != nil {
		t.Fatalf("login manager: %v", err)
	}
	herds := service.NewHerd(dependencies)
	herd, err := herds.CreateHerd(ctx, login.Principal, "Sale Herd", 4)
	if err != nil {
		t.Fatalf("create herd: %v", err)
	}
	animal, err := herds.RegisterAnimal(ctx, login.Principal, service.RegisterAnimalCommand{
		Tag: "SALE-012", Name: "Iris", HerdID: herd.ID, BirthDate: source.Now().AddDate(-3, 0, 0),
	}, "sale-register-012")
	if err != nil {
		t.Fatalf("register animal: %v", err)
	}
	lactation, err := herds.OpenLactation(ctx, login.Principal, animal.ID, source.Now().AddDate(0, -2, 0))
	if err != nil {
		t.Fatalf("open lactation: %v", err)
	}
	if _, err := herds.DryLactation(ctx, login.Principal, lactation.ID); err != nil {
		t.Fatalf("dry lactation: %v", err)
	}
	if _, err := herds.CloseLactation(ctx, login.Principal, lactation.ID); err != nil {
		t.Fatalf("close lactation: %v", err)
	}
	beforeAnimal, err := store.Repositories().Animals().ByID(ctx, animal.ID)
	if err != nil {
		t.Fatalf("load eligible animal: %v", err)
	}
	beforeHerd, err := store.Repositories().Herds().ByID(ctx, herd.ID)
	if err != nil {
		t.Fatalf("load herd before sale: %v", err)
	}

	raw, err := sql.Open("sqlite", "file:"+filepath.ToSlash(databasePath))
	if err != nil {
		t.Fatalf("open failure injector: %v", err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	if _, err := raw.ExecContext(ctx, `CREATE TRIGGER reject_sale_event BEFORE INSERT ON outbox_jobs WHEN NEW.kind='animal-sold' BEGIN SELECT RAISE(ABORT, 'forced sale event failure'); END`); err != nil {
		t.Fatalf("install outbox failure: %v", err)
	}

	services := httpapi.Services{
		Auth: auth, Herd: herds, Feed: service.NewFeed(dependencies), Milking: service.NewMilking(dependencies),
		Health: service.NewHealth(dependencies), Queries: service.NewQueries(dependencies),
	}
	handler := httpapi.Router(slog.New(slog.NewTextHandler(io.Discard, nil)), store, services)
	requestSale := func() *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/v1/animals/%d/sell", animal.ID), bytes.NewBufferString(fmt.Sprintf(`{"version":%d}`, beforeAnimal.Version)))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Authorization", "Bearer "+login.Token)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}

	first := requestSale()
	if first.Code != http.StatusInternalServerError {
		t.Fatalf("sale with failed event status=%d body=%s, want 500", first.Code, first.Body.String())
	}
	afterAnimal, err := store.Repositories().Animals().ByID(ctx, animal.ID)
	if err != nil {
		t.Fatalf("load animal after failed sale: %v", err)
	}
	afterHerd, err := store.Repositories().Herds().ByID(ctx, herd.ID)
	if err != nil {
		t.Fatalf("load herd after failed sale: %v", err)
	}
	audits, totalAudits, err := store.Repositories().Audits().List(ctx, ports.AuditFilter{Action: "animal.sold", Page: ports.Page{Limit: 10}})
	if err != nil {
		t.Fatalf("list sale audits: %v", err)
	}
	var saleJobs int
	if err := raw.QueryRowContext(ctx, `SELECT COUNT(*) FROM outbox_jobs WHERE kind='animal-sold'`).Scan(&saleJobs); err != nil {
		t.Fatalf("count sale jobs: %v", err)
	}
	if afterAnimal.Status != beforeAnimal.Status || afterAnimal.Version != beforeAnimal.Version || afterHerd.Occupancy != beforeHerd.Occupancy || totalAudits != 0 || len(audits) != 0 || saleJobs != 0 {
		t.Fatalf("failed sale committed partial state: animal=%s/v%d want %s/v%d herd=%d want %d audits=%d/%d jobs=%d", afterAnimal.Status, afterAnimal.Version, beforeAnimal.Status, beforeAnimal.Version, afterHerd.Occupancy, beforeHerd.Occupancy, totalAudits, len(audits), saleJobs)
	}

	retry := requestSale()
	if retry.Code != http.StatusInternalServerError {
		t.Fatalf("retry with original version status=%d body=%s, want event failure 500", retry.Code, retry.Body.String())
	}
	retriedAnimal, err := store.Repositories().Animals().ByID(ctx, animal.ID)
	if err != nil {
		t.Fatalf("load animal after retry: %v", err)
	}
	if retriedAnimal.Status != beforeAnimal.Status || retriedAnimal.Version != beforeAnimal.Version {
		t.Fatalf("retry changed animal to %s/v%d, want %s/v%d", retriedAnimal.Status, retriedAnimal.Version, beforeAnimal.Status, beforeAnimal.Version)
	}
}
