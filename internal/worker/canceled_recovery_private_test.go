package worker_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/clock"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/storage/sqlite"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/worker"
)

var canceledRecoveryDatabaseSequence atomic.Int64

func TestCanceledDeliverySurvivesRestartRecovery(t *testing.T) {
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	databaseURI := fmt.Sprintf("file:canceled-recovery-%d?mode=memory&cache=shared", canceledRecoveryDatabaseSequence.Add(1))
	store, err := sqlite.Open(ctx, databaseURI, time.Second)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	now := clock.NewFixed(time.Now().UTC())
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	started := make(chan struct{})
	interrupted := worker.HandlerFunc(func(handlerCtx context.Context, _ string, _ json.RawMessage) error {
		close(started)
		<-handlerCtx.Done()
		return handlerCtx.Err()
	})
	first, err := worker.New(store, store.Repositories(), now, interrupted, logger, worker.Config{
		Poll: 5 * time.Millisecond, Lease: time.Second, MaxAttempts: 1, Owner: "stopping-worker",
	})
	if err != nil {
		t.Fatalf("new stopping worker: %v", err)
	}
	job, err := store.Repositories().Jobs().Enqueue(ctx, domain.OutboxJob{
		Kind: "health-alert", AggregateID: "case-81", Payload: []byte(`{"animal_id":81,"severity":"critical"}`),
		Status: domain.JobPending, AvailableAt: now.Now(), CreatedAt: now.Now(), UpdatedAt: now.Now(),
	})
	if err != nil {
		t.Fatalf("enqueue alert: %v", err)
	}

	processingCtx, cancelProcessing := context.WithCancel(ctx)
	processingDone := make(chan error, 1)
	go func() { processingDone <- first.ProcessOne(processingCtx) }()
	select {
	case <-started:
		cancelProcessing()
	case <-ctx.Done():
		t.Fatalf("handler did not start: %v", ctx.Err())
	}
	if err := <-processingDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled processing error = %v, want context.Canceled", err)
	}

	leased, err := store.Repositories().Jobs().ByID(ctx, job.ID)
	if err != nil {
		t.Fatalf("read canceled job: %v", err)
	}
	if leased.Status != domain.JobRunning || leased.Attempts != 0 || leased.LeaseOwner != "stopping-worker" || leased.LeaseUntil == nil {
		t.Fatalf("canceled delivery consumed its retry or lost recovery lease: %+v", leased)
	}

	now.Advance(2 * time.Second)
	var delivered atomic.Int32
	restarted, err := worker.New(store, store.Repositories(), now, worker.HandlerFunc(func(_ context.Context, kind string, payload json.RawMessage) error {
		if kind != "health-alert" || string(payload) != `{"animal_id":81,"severity":"critical"}` {
			return fmt.Errorf("unexpected recovered alert %s: %s", kind, payload)
		}
		delivered.Add(1)
		return nil
	}), logger, worker.Config{Poll: 5 * time.Millisecond, Lease: time.Second, MaxAttempts: 1, Owner: "restarted-worker"})
	if err != nil {
		t.Fatalf("new restarted worker: %v", err)
	}
	restartCtx, cancelRestart := context.WithCancel(ctx)
	restartDone := make(chan error, 1)
	go func() { restartDone <- restarted.Run(restartCtx) }()
	for delivered.Load() == 0 {
		select {
		case <-ctx.Done():
			cancelRestart()
			t.Fatalf("restarted worker did not recover alert: %v", ctx.Err())
		case <-time.After(5 * time.Millisecond):
		}
	}
	cancelRestart()
	if err := <-restartDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("restart exit error = %v, want context.Canceled", err)
	}
	stored, err := store.Repositories().Jobs().ByID(ctx, job.ID)
	if err != nil {
		t.Fatalf("read recovered job: %v", err)
	}
	if delivered.Load() != 1 || stored.Status != domain.JobSucceeded || stored.Attempts != 0 {
		t.Fatalf("recovered delivery calls=%d job=%+v", delivered.Load(), stored)
	}
}
