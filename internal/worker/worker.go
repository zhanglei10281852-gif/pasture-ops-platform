package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/clock"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/ports"
)

type Config struct {
	Poll        time.Duration
	Lease       time.Duration
	MaxAttempts int
	Owner       string
}

type Worker struct {
	tx       ports.Transactor
	repos    ports.Tx
	clock    clock.Clock
	handler  ports.JobHandler
	logger   *slog.Logger
	config   Config
	outcomes chan deliveryOutcome
	done     chan struct{}
	once     sync.Once
}

func New(tx ports.Transactor, repos ports.Tx, source clock.Clock, handler ports.JobHandler, logger *slog.Logger, config Config) (*Worker, error) {
	if tx == nil || repos == nil || source == nil || handler == nil {
		return nil, errors.New("worker dependencies are required")
	}
	if config.Poll <= 0 || config.Lease <= config.Poll || config.MaxAttempts < 1 {
		return nil, errors.New("worker timing configuration is invalid")
	}
	if config.Owner == "" {
		config.Owner = fmt.Sprintf("pasture-%d-%d", time.Now().UnixNano(), rand.IntN(100000))
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Worker{tx: tx, repos: repos, clock: source, handler: handler, logger: logger, config: config, outcomes: make(chan deliveryOutcome), done: make(chan struct{})}, nil
}

func (w *Worker) Run(ctx context.Context) error {
	now := w.clock.Now()
	if count, err := w.repos.Jobs().RecoverExpired(ctx, now); err != nil {
		return fmt.Errorf("recover expired jobs: %w", err)
	} else if count > 0 {
		w.logger.Info("recovered expired jobs", "count", count)
	}
	ticker := time.NewTicker(w.config.Poll)
	defer ticker.Stop()
	defer w.once.Do(func() { close(w.done) })
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if err := w.ProcessOne(ctx); err != nil && !apperr.IsKind(err, apperr.ErrNotFound) {
				w.logger.Error("outbox processing failed", "error", err)
			}
		}
	}
}

func (w *Worker) ProcessOne(ctx context.Context) error {
	now := w.clock.Now()
	job, err := w.repos.Jobs().Claim(ctx, w.config.Owner, now.Add(w.config.Lease), now)
	if err != nil {
		return err
	}
	handleCtx, cancel := context.WithDeadline(ctx, now.Add(w.config.Lease))
	defer cancel()
	w.dispatch(handleCtx, job.Kind, job.Payload)
	var handleErr error
	select {
	case <-ctx.Done():
		return ctx.Err()
	case outcome := <-w.outcomes:
		handleErr = outcome.err
	}
	finishedAt := w.clock.Now()
	return w.tx.WithinTx(ctx, func(tx ports.Tx) error {
		fresh, err := tx.Jobs().ByID(ctx, job.ID)
		if err != nil {
			return err
		}
		if handleErr == nil {
			if err := fresh.Succeed(w.config.Owner, finishedAt); err != nil {
				return err
			}
			return tx.Jobs().Save(ctx, fresh)
		}
		if err := fresh.Fail(w.config.Owner, handleErr, w.config.MaxAttempts, finishedAt); err != nil {
			return err
		}
		return tx.Jobs().Save(ctx, fresh)
	})
}

func (w *Worker) Done() <-chan struct{} { return w.done }

type HandlerFunc func(context.Context, string, json.RawMessage) error

func (f HandlerFunc) Handle(ctx context.Context, kind string, payload json.RawMessage) error {
	return f(ctx, kind, payload)
}
