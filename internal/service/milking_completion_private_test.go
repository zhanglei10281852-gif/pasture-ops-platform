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

var errMilkingCompletionOutbox = errors.New("completion outbox unavailable")

type completionFaultTransactor struct {
	base       ports.Transactor
	failOutbox bool
}

func (t *completionFaultTransactor) WithinTx(ctx context.Context, operation func(ports.Tx) error) error {
	return t.base.WithinTx(ctx, func(tx ports.Tx) error {
		return operation(completionFaultTx{Tx: tx, failOutbox: &t.failOutbox})
	})
}

type completionFaultTx struct {
	ports.Tx
	failOutbox *bool
}

func (t completionFaultTx) Jobs() ports.JobRepository {
	return completionFaultJobs{JobRepository: t.Tx.Jobs(), failOutbox: t.failOutbox}
}

type completionFaultJobs struct {
	ports.JobRepository
	failOutbox *bool
}

func (r completionFaultJobs) Enqueue(ctx context.Context, job domain.OutboxJob) (domain.OutboxJob, error) {
	if *r.failOutbox && job.Kind == "milking-completed" {
		return domain.OutboxJob{}, errMilkingCompletionOutbox
	}
	return r.JobRepository.Enqueue(ctx, job)
}

func TestMilkingCompletionFailureRollsBackBatch(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "milking-completion.db"), 2*time.Second)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	now := clock.NewFixed(time.Date(2026, 8, 27, 5, 30, 0, 0, time.UTC))
	tx := &completionFaultTransactor{base: store}
	dependencies := service.Dependencies{Tx: tx, Repos: store.Repositories(), Clock: now}
	auth := service.NewAuth(dependencies, time.Hour)
	if _, err := auth.SeedUser(ctx, "milking-manager", "milking-manager-password", domain.RoleManager); err != nil {
		t.Fatalf("seed manager: %v", err)
	}
	login, err := auth.Login(ctx, "milking-manager", "milking-manager-password")
	if err != nil {
		t.Fatalf("login manager: %v", err)
	}

	herds := service.NewHerd(dependencies)
	herd, err := herds.CreateHerd(ctx, login.Principal, "Rollback Herd", 4)
	if err != nil {
		t.Fatalf("create herd: %v", err)
	}
	animal, err := herds.RegisterAnimal(ctx, login.Principal, service.RegisterAnimalCommand{
		Tag: "ROLLBACK-1", Name: "Willow", HerdID: herd.ID, BirthDate: now.Now().AddDate(-3, 0, 0),
	}, "rollback-animal")
	if err != nil {
		t.Fatalf("register animal: %v", err)
	}
	if _, err := herds.OpenLactation(ctx, login.Principal, animal.ID, now.Now().AddDate(0, -2, 0)); err != nil {
		t.Fatalf("open lactation: %v", err)
	}

	milking := service.NewMilking(dependencies)
	batch, err := milking.Plan(ctx, login.Principal, herd.ID, "morning-rollback")
	if err != nil {
		t.Fatalf("plan batch: %v", err)
	}
	batch, err = milking.Start(ctx, login.Principal, batch.ID)
	if err != nil {
		t.Fatalf("start batch: %v", err)
	}
	if _, err := milking.Record(ctx, login.Principal, service.RecordMilkCommand{
		BatchID: batch.ID, AnimalID: animal.ID, Liters: 18.75, Temperature: 37.2,
	}); err != nil {
		t.Fatalf("record milk: %v", err)
	}
	before, err := store.Repositories().Milking().BatchByID(ctx, batch.ID)
	if err != nil {
		t.Fatalf("read running batch: %v", err)
	}

	tx.failOutbox = true
	if _, err := milking.Complete(ctx, login.Principal, batch.ID); !errors.Is(err, errMilkingCompletionOutbox) {
		t.Fatalf("complete error = %v, want outbox failure", err)
	}
	afterFailure, err := store.Repositories().Milking().BatchByID(ctx, batch.ID)
	if err != nil {
		t.Fatalf("read batch after failure: %v", err)
	}
	if afterFailure.Status != domain.MilkingRunning || afterFailure.Version != before.Version || afterFailure.CompletedAt != nil {
		t.Fatalf("failed completion leaked durable state: before=%+v after=%+v", before, afterFailure)
	}
	audits, total, err := store.Repositories().Audits().List(ctx, ports.AuditFilter{
		Action: "milking.completed", ObjectType: "milking_batch", Page: ports.Page{Limit: 10},
	})
	if err != nil {
		t.Fatalf("list completion audits: %v", err)
	}
	if total != 0 || len(audits) != 0 {
		t.Fatalf("failed completion persisted audit: total=%d audits=%+v", total, audits)
	}

	tx.failOutbox = false
	completed, err := milking.Complete(ctx, login.Principal, batch.ID)
	if err != nil {
		t.Fatalf("retry completion after recovery: %v", err)
	}
	if completed.Status != domain.MilkingCompleted || completed.CompletedAt == nil {
		t.Fatalf("retry completion = %+v, want completed", completed)
	}
	job, err := store.Repositories().Jobs().Claim(ctx, "completion-check", now.Now().Add(time.Minute), now.Now())
	if err != nil {
		t.Fatalf("claim completion job: %v", err)
	}
	if job.Kind != "milking-completed" {
		t.Fatalf("completion job kind = %q", job.Kind)
	}
}
