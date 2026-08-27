package maintenance

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/clock"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/ports"
)

type Result struct {
	ExpiredSessions    int64 `json:"expired_sessions"`
	ExpiredIdempotency int64 `json:"expired_idempotency"`
	RecoveredJobs      int64 `json:"recovered_jobs"`
}

type Runner struct {
	repos  ports.Tx
	clock  clock.Clock
	logger *slog.Logger
}

func New(repos ports.Tx, source clock.Clock, logger *slog.Logger) *Runner {
	if logger == nil {
		logger = slog.Default()
	}
	return &Runner{repos: repos, clock: source, logger: logger}
}

func (r *Runner) Sweep(ctx context.Context) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	now := r.clock.Now()
	result := Result{}
	var err error
	if result.ExpiredSessions, err = r.repos.Sessions().DeleteExpired(ctx, now); err != nil {
		return Result{}, fmt.Errorf("delete expired sessions: %w", err)
	}
	if result.ExpiredIdempotency, err = r.repos.Idempotency().DeleteExpired(ctx, now); err != nil {
		return Result{}, fmt.Errorf("delete expired idempotency records: %w", err)
	}
	if result.RecoveredJobs, err = r.repos.Jobs().RecoverExpired(ctx, now); err != nil {
		return Result{}, fmt.Errorf("recover expired jobs: %w", err)
	}
	r.logger.Info("maintenance sweep completed", "expired_sessions", result.ExpiredSessions, "expired_idempotency", result.ExpiredIdempotency, "recovered_jobs", result.RecoveredJobs)
	return result, nil
}

func (r *Runner) Run(ctx context.Context, interval time.Duration) error {
	if interval <= 0 {
		return fmt.Errorf("maintenance interval must be positive")
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if _, err := r.Sweep(ctx); err != nil {
				r.logger.Error("maintenance sweep failed", "error", err)
			}
		}
	}
}
