package maintenance

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/clock"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/ports"
)

type failingSessionCleanup struct {
	ports.SessionRepository
	err error
}

func (r failingSessionCleanup) DeleteExpired(context.Context, time.Time) (int64, error) {
	return 0, r.err
}

type countingIdempotencyCleanup struct {
	ports.IdempotencyRepository
	calls *int
}

func (r countingIdempotencyCleanup) DeleteExpired(context.Context, time.Time) (int64, error) {
	(*r.calls)++
	return 7, nil
}

type countingJobRecovery struct {
	ports.JobRepository
	calls *int
}

func (r countingJobRecovery) RecoverExpired(context.Context, time.Time) (int64, error) {
	(*r.calls)++
	return 3, nil
}

type maintenanceRepositories struct {
	ports.Tx
	sessions    ports.SessionRepository
	idempotency ports.IdempotencyRepository
	jobs        ports.JobRepository
}

func (r maintenanceRepositories) Sessions() ports.SessionRepository        { return r.sessions }
func (r maintenanceRepositories) Idempotency() ports.IdempotencyRepository { return r.idempotency }
func (r maintenanceRepositories) Jobs() ports.JobRepository                { return r.jobs }

func TestSweepDoesNotHideEarlierCleanupFailure(t *testing.T) {
	sentinel := errors.New("storage unavailable")
	idempotencyCalls, jobCalls := 0, 0
	repositories := maintenanceRepositories{
		sessions:    failingSessionCleanup{err: sentinel},
		idempotency: countingIdempotencyCleanup{calls: &idempotencyCalls},
		jobs:        countingJobRecovery{calls: &jobCalls},
	}
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	runner := New(repositories, clock.NewFixed(time.Date(2026, 8, 27, 9, 0, 0, 0, time.UTC)), logger)

	result, err := runner.Sweep(context.Background())
	if !errors.Is(err, sentinel) || idempotencyCalls != 0 || jobCalls != 0 || strings.Contains(logs.String(), "maintenance sweep completed") {
		t.Fatalf("failed sweep = result:%+v error:%v idempotency_calls:%d job_calls:%d logs:%q; want original error, no later cleanup, and no success log", result, err, idempotencyCalls, jobCalls, logs.String())
	}
	if result != (Result{}) {
		t.Fatalf("failed sweep result = %+v, want zero result", result)
	}
}
