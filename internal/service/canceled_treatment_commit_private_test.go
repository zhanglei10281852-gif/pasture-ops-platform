package service_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/clock"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/ports"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/service"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/storage/sqlite"
)

type treatmentBarrierTransactor struct {
	inner    ports.Transactor
	entered  chan struct{}
	release  chan struct{}
	finished chan struct{}
	once     sync.Once
}

func (b *treatmentBarrierTransactor) WithinTx(ctx context.Context, fn func(ports.Tx) error) error {
	b.once.Do(func() { close(b.entered) })
	defer close(b.finished)
	select {
	case <-b.release:
	case <-ctx.Done():
		return ctx.Err()
	}
	return b.inner.WithinTx(ctx, fn)
}

func TestCanceledTreatmentDoesNotCommitLater(t *testing.T) {
	ctx := context.Background()
	databasePath := filepath.Join(t.TempDir(), "treatment.db")
	store, err := sqlite.Open(ctx, databasePath, 2*time.Second)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	source := clock.NewFixed(time.Date(2026, 8, 27, 9, 0, 0, 0, time.UTC))
	dependencies := service.Dependencies{Tx: store, Repos: store.Repositories(), Clock: source}
	auth := service.NewAuth(dependencies, time.Hour)
	if _, err := auth.SeedUser(ctx, "treatment-manager", "treatment-manager-pass", domain.RoleManager); err != nil {
		t.Fatalf("seed manager: %v", err)
	}
	if _, err := auth.SeedUser(ctx, "treatment-vet", "treatment-veterinarian-pass", domain.RoleVeterinarian); err != nil {
		t.Fatalf("seed veterinarian: %v", err)
	}
	managerLogin, err := auth.Login(ctx, "treatment-manager", "treatment-manager-pass")
	if err != nil {
		t.Fatalf("login manager: %v", err)
	}
	vetLogin, err := auth.Login(ctx, "treatment-vet", "treatment-veterinarian-pass")
	if err != nil {
		t.Fatalf("login veterinarian: %v", err)
	}
	herds := service.NewHerd(dependencies)
	health := service.NewHealth(dependencies)
	herd, err := herds.CreateHerd(ctx, managerLogin.Principal, "Treatment Herd", 4)
	if err != nil {
		t.Fatalf("create herd: %v", err)
	}
	animal, err := herds.RegisterAnimal(ctx, managerLogin.Principal, service.RegisterAnimalCommand{
		Tag: "TREAT-013", Name: "Maple", HerdID: herd.ID, BirthDate: source.Now().AddDate(-3, 0, 0),
	}, "treatment-register-013")
	if err != nil {
		t.Fatalf("register animal: %v", err)
	}
	healthCase, err := health.Report(ctx, managerLogin.Principal, animal.ID, "mild hoof irritation after inspection", domain.SeverityLow)
	if err != nil {
		t.Fatalf("report case: %v", err)
	}
	if _, err := health.Triage(ctx, vetLogin.Principal, healthCase.ID, domain.SeverityLow); err != nil {
		t.Fatalf("triage case: %v", err)
	}
	treatment, err := health.AddTreatment(ctx, vetLogin.Principal, healthCase.ID, "clean and apply protective dressing", source.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("add treatment: %v", err)
	}

	barrier := &treatmentBarrierTransactor{
		inner: store, entered: make(chan struct{}), release: make(chan struct{}), finished: make(chan struct{}),
	}
	blocked := service.NewHealth(service.Dependencies{Tx: barrier, Repos: store.Repositories(), Clock: source})
	requestCtx, cancel := context.WithCancel(ctx)
	result := make(chan error, 1)
	go func() {
		_, callErr := blocked.CompleteTreatment(requestCtx, vetLogin.Principal, treatment.ID, "hoof stable after dressing")
		result <- callErr
	}()
	<-barrier.entered
	cancel()
	if callErr := <-result; !errors.Is(callErr, context.Canceled) {
		t.Fatalf("complete after cancellation error=%v, want context canceled", callErr)
	}
	close(barrier.release)
	<-barrier.finished

	stored, err := store.Repositories().Health().TreatmentByID(ctx, treatment.ID)
	if err != nil {
		t.Fatalf("read canceled treatment: %v", err)
	}
	audits, auditTotal, err := store.Repositories().Audits().List(ctx, ports.AuditFilter{
		Action: "treatment.completed", ObjectType: "treatment", ObjectID: strconv.FormatInt(treatment.ID, 10), Page: ports.Page{Limit: 10},
	})
	if err != nil {
		t.Fatalf("list completion audits: %v", err)
	}
	raw, err := sql.Open("sqlite", "file:"+filepath.ToSlash(databasePath))
	if err != nil {
		t.Fatalf("open inspection connection: %v", err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	var jobs int
	if err := raw.QueryRowContext(ctx, `SELECT COUNT(*) FROM outbox_jobs WHERE kind='treatment-completed' AND aggregate_id=?`, treatment.ID).Scan(&jobs); err != nil {
		t.Fatalf("count completion jobs: %v", err)
	}
	if stored.CompletedAt != nil || stored.Version != treatment.Version || auditTotal != 0 || len(audits) != 0 || jobs != 0 {
		t.Fatalf("canceled treatment committed later: completed=%v version=%d want=%d audits=%d/%d jobs=%d", stored.CompletedAt, stored.Version, treatment.Version, auditTotal, len(audits), jobs)
	}

	normal, err := health.AddTreatment(ctx, vetLogin.Principal, healthCase.ID, "repeat examination and dressing change", source.Now().Add(2*time.Hour))
	if err != nil {
		t.Fatalf("add normal treatment: %v", err)
	}
	completed, err := health.CompleteTreatment(ctx, vetLogin.Principal, normal.ID, "recovery remains on schedule")
	if err != nil {
		t.Fatalf("complete normal treatment: %v", err)
	}
	if completed.CompletedAt == nil {
		t.Fatal("normal treatment did not complete")
	}
	if _, err := store.Repositories().Jobs().ByID(ctx, 1); err != nil {
		t.Fatalf("read normal completion job: %v", err)
	}
}
