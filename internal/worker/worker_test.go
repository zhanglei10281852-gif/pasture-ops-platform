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

type fixture struct {
	ctx    context.Context
	store  *sqlite.Store
	clock  *clock.Fixed
	worker *worker.Worker
}

var databaseSequence atomic.Int64

func newFixture(t *testing.T, maxAttempts int, handler worker.HandlerFunc) *fixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	databaseURI := fmt.Sprintf("file:worker-test-%d?mode=memory&cache=shared", databaseSequence.Add(1))
	store, err := sqlite.Open(ctx, databaseURI, 2*time.Second)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	source := clock.NewFixed(time.Now().UTC())
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	processor, err := worker.New(store, store.Repositories(), source, handler, logger, worker.Config{
		Poll:        10 * time.Millisecond,
		Lease:       time.Second,
		MaxAttempts: maxAttempts,
		Owner:       "worker-test",
	})
	if err != nil {
		t.Fatalf("new worker: %v", err)
	}
	return &fixture{ctx: ctx, store: store, clock: source, worker: processor}
}

func (f *fixture) enqueue(t *testing.T) domain.OutboxJob {
	t.Helper()
	now := f.clock.Now()
	job, err := f.store.Repositories().Jobs().Enqueue(f.ctx, domain.OutboxJob{
		Kind:        "health.case.reported",
		AggregateID: "animal-42",
		Payload:     []byte(`{"animal_id":42,"severity":"high"}`),
		Status:      domain.JobPending,
		AvailableAt: now,
		CreatedAt:   now,
		UpdatedAt:   now,
	})
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	return job
}

func TestProcessOneMarksSuccessfulJobSucceeded(t *testing.T) {
	var calls atomic.Int32
	fx := newFixture(t, 3, func(ctx context.Context, kind string, payload json.RawMessage) error {
		calls.Add(1)
		if _, ok := ctx.Deadline(); !ok {
			t.Error("handler context has no lease deadline")
		}
		if kind != "health.case.reported" {
			t.Errorf("kind = %q", kind)
		}
		if string(payload) != `{"animal_id":42,"severity":"high"}` {
			t.Errorf("payload = %s", payload)
		}
		return nil
	})
	job := fx.enqueue(t)

	if err := fx.worker.ProcessOne(fx.ctx); err != nil {
		t.Fatalf("ProcessOne: %v", err)
	}
	stored, err := fx.store.Repositories().Jobs().ByID(fx.ctx, job.ID)
	if err != nil {
		t.Fatalf("load job: %v", err)
	}
	if calls.Load() != 1 || stored.Status != domain.JobSucceeded {
		t.Fatalf("calls=%d status=%s, want 1/%s", calls.Load(), stored.Status, domain.JobSucceeded)
	}
	if stored.LeaseOwner != "" || stored.LeaseUntil != nil || stored.LastError != "" {
		t.Fatalf("successful job retained lease/error: %+v", stored)
	}
}

func TestProcessOnePersistsBackoffThenMarksJobDead(t *testing.T) {
	handleErr := errors.New("notification gateway unavailable")
	fx := newFixture(t, 2, func(context.Context, string, json.RawMessage) error { return handleErr })
	job := fx.enqueue(t)

	if err := fx.worker.ProcessOne(fx.ctx); err != nil {
		t.Fatalf("first ProcessOne: %v", err)
	}
	first, err := fx.store.Repositories().Jobs().ByID(fx.ctx, job.ID)
	if err != nil {
		t.Fatalf("load retrying job: %v", err)
	}
	if first.Status != domain.JobPending || first.Attempts != 1 || first.LastError != handleErr.Error() {
		t.Fatalf("first failure = %+v", first)
	}
	if !first.AvailableAt.Equal(fx.clock.Now().Add(time.Second)) {
		t.Fatalf("available_at=%s, want one-second backoff", first.AvailableAt)
	}

	fx.clock.Advance(time.Second)
	if err := fx.worker.ProcessOne(fx.ctx); err != nil {
		t.Fatalf("second ProcessOne: %v", err)
	}
	dead, err := fx.store.Repositories().Jobs().ByID(fx.ctx, job.ID)
	if err != nil {
		t.Fatalf("load dead job: %v", err)
	}
	if dead.Status != domain.JobDead || dead.Attempts != 2 || dead.LeaseOwner != "" || dead.LeaseUntil != nil {
		t.Fatalf("terminal failure = %+v", dead)
	}
}

func TestCanceledProcessingLeavesLeaseForRestartRecovery(t *testing.T) {
	fx := newFixture(t, 3, func(ctx context.Context, _ string, _ json.RawMessage) error {
		<-ctx.Done()
		return ctx.Err()
	})
	job := fx.enqueue(t)
	canceled, cancel := context.WithCancel(fx.ctx)
	cancel()

	if err := fx.worker.ProcessOne(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("ProcessOne error = %v, want context.Canceled", err)
	}
	stored, err := fx.store.Repositories().Jobs().ByID(fx.ctx, job.ID)
	if err != nil {
		t.Fatalf("load leased job: %v", err)
	}
	if stored.Status != domain.JobPending {
		t.Fatalf("status=%s, want pending because canceled claim never committed", stored.Status)
	}

	if err := fx.worker.ProcessOne(fx.ctx); err != nil {
		t.Fatalf("healthy retry: %v", err)
	}
	failed, err := fx.store.Repositories().Jobs().ByID(fx.ctx, job.ID)
	if err != nil {
		t.Fatalf("load failed job: %v", err)
	}
	if failed.Status != domain.JobPending || failed.Attempts != 1 {
		t.Fatalf("failed retry = %+v", failed)
	}
}

func TestRunRecoversExpiredLeaseBeforePolling(t *testing.T) {
	var calls atomic.Int32
	fx := newFixture(t, 3, func(context.Context, string, json.RawMessage) error {
		calls.Add(1)
		return nil
	})
	job := fx.enqueue(t)
	now := fx.clock.Now()
	if _, err := fx.store.Repositories().Jobs().Claim(fx.ctx, "crashed-worker", now.Add(time.Second), now); err != nil {
		t.Fatalf("claim as crashed worker: %v", err)
	}
	fx.clock.Advance(2 * time.Second)

	runCtx, cancel := context.WithCancel(fx.ctx)
	done := make(chan error, 1)
	go func() { done <- fx.worker.Run(runCtx) }()
	deadline := time.After(2 * time.Second)
	var stored domain.OutboxJob
	for {
		var err error
		stored, err = fx.store.Repositories().Jobs().ByID(fx.ctx, job.ID)
		if err != nil {
			cancel()
			t.Fatalf("load recovered job: %v", err)
		}
		if calls.Load() > 0 && stored.Status == domain.JobSucceeded {
			break
		}
		select {
		case <-deadline:
			cancel()
			t.Fatalf("worker did not persist recovered job success: calls=%d status=%s", calls.Load(), stored.Status)
		case <-time.After(5 * time.Millisecond):
		}
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Run error = %v, want context.Canceled", err)
	}
	<-fx.worker.Done()
	if stored.Status != domain.JobSucceeded {
		t.Fatalf("status=%s, want succeeded", stored.Status)
	}
}
