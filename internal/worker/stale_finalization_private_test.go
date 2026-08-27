package worker_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/clock"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/storage/sqlite"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/worker"
)

func TestStaleWorkerCannotResurrectSucceededTreatmentNotification(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "stale-worker.db"), 2*time.Second)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()
	source := clock.NewFixed(time.Date(2026, 8, 27, 9, 0, 0, 0, time.UTC))
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	config := func(owner string) worker.Config {
		return worker.Config{Poll: 10 * time.Millisecond, Lease: time.Second, MaxAttempts: 3, Owner: owner}
	}
	newWorker := func(owner string, handler worker.HandlerFunc) *worker.Worker {
		processor, err := worker.New(store, store.Repositories(), source, handler, logger, config(owner))
		if err != nil {
			t.Fatalf("new worker %s: %v", owner, err)
		}
		return processor
	}
	enqueue := func(aggregate string) domain.OutboxJob {
		now := source.Now()
		job, err := store.Repositories().Jobs().Enqueue(ctx, domain.OutboxJob{
			Kind: "treatment-completed", AggregateID: aggregate,
			Payload: []byte(`{"health_case_id":77}`), Status: domain.JobPending,
			AvailableAt: now, CreatedAt: now, UpdatedAt: now,
		})
		if err != nil {
			t.Fatalf("enqueue %s: %v", aggregate, err)
		}
		return job
	}

	job := enqueue("treatment-77")
	started := make(chan struct{})
	release := make(chan struct{})
	oldFailure := errors.New("old delivery timed out")
	old := newWorker("worker-old", func(context.Context, string, json.RawMessage) error {
		close(started)
		<-release
		return oldFailure
	})
	var deliveries atomic.Int32
	current := newWorker("worker-current", func(context.Context, string, json.RawMessage) error {
		deliveries.Add(1)
		return nil
	})
	oldDone := make(chan error, 1)
	go func() { oldDone <- old.ProcessOne(ctx) }()
	<-started
	source.Advance(2 * time.Second)
	if err := current.ProcessOne(ctx); err != nil {
		t.Fatalf("current worker takeover: %v", err)
	}
	close(release)
	if err := <-oldDone; err != nil && !apperr.IsKind(err, apperr.ErrConflict) {
		t.Fatalf("old worker finalization error = %v, want nil or ownership conflict", err)
	}
	stored, err := store.Repositories().Jobs().ByID(ctx, job.ID)
	if err != nil {
		t.Fatalf("load completed job: %v", err)
	}
	if stored.Status != domain.JobSucceeded || stored.Attempts != 0 || stored.LastError != "" {
		t.Fatalf("late old-worker failure resurrected completed job: %+v", stored)
	}
	source.Advance(time.Second)
	if err := current.ProcessOne(ctx); !apperr.IsKind(err, apperr.ErrNotFound) {
		t.Fatalf("claim after success error = %v, want no claimable job", err)
	}
	if deliveries.Load() != 1 {
		t.Fatalf("treatment notification deliveries = %d, want exactly 1", deliveries.Load())
	}

	retryJob := enqueue("treatment-88")
	retryErr := errors.New("gateway unavailable")
	retrying := newWorker("worker-retry", func(context.Context, string, json.RawMessage) error { return retryErr })
	if err := retrying.ProcessOne(ctx); err != nil {
		t.Fatalf("ordinary failure: %v", err)
	}
	retryingState, err := store.Repositories().Jobs().ByID(ctx, retryJob.ID)
	if err != nil {
		t.Fatalf("load retrying job: %v", err)
	}
	if retryingState.Status != domain.JobPending || retryingState.Attempts != 1 || retryingState.LastError != retryErr.Error() {
		t.Fatalf("ordinary failure state = %+v", retryingState)
	}
	source.Advance(time.Second)
	if _, err := store.Repositories().Jobs().Claim(ctx, "expired-owner", source.Now().Add(time.Second), source.Now()); err != nil {
		t.Fatalf("claim retrying job: %v", err)
	}
	source.Advance(2 * time.Second)
	if err := current.ProcessOne(ctx); err != nil {
		t.Fatalf("reclaim expired running job: %v", err)
	}
	recovered, err := store.Repositories().Jobs().ByID(ctx, retryJob.ID)
	if err != nil {
		t.Fatalf("load recovered job: %v", err)
	}
	if recovered.Status != domain.JobSucceeded {
		t.Fatalf("recovered job = %+v, want succeeded", recovered)
	}
}
