package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/clock"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/config"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/eventhandler"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/healthcheck"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/httpapi"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/service"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/storage/sqlite"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/worker"
)

type App struct {
	config       config.Config
	logger       *slog.Logger
	store        *sqlite.Store
	server       *http.Server
	worker       *worker.Worker
	cancelWorker context.CancelFunc
}

func Build(ctx context.Context, cfg config.Config, logger *slog.Logger) (*App, error) {
	if logger == nil {
		logger = slog.New(slog.NewJSONHandler(os.Stdout, nil))
	}
	store, err := sqlite.Open(ctx, cfg.DatabasePath, cfg.DatabaseBusyTimeout)
	if err != nil {
		return nil, err
	}
	dependencies := service.Dependencies{Tx: store, Repos: store.Repositories(), Clock: clock.System{}}
	auth := service.NewAuth(dependencies, cfg.SessionTTL)
	if _, err := auth.SeedUser(ctx, "manager", cfg.SeedAdminPassword, domain.RoleManager); err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("seed manager: %w", err)
	}
	if _, err := auth.SeedUser(ctx, "veterinarian", cfg.SeedAdminPassword, domain.RoleVeterinarian); err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("seed veterinarian: %w", err)
	}
	handler, err := eventhandler.New(eventhandler.NewLogSink(logger), logger)
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	background, err := worker.New(store, store.Repositories(), clock.System{}, handler, logger, worker.Config{Poll: cfg.WorkerPoll, Lease: cfg.WorkerLease, MaxAttempts: cfg.WorkerMaxAttempts})
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	services := httpapi.Services{Auth: auth, Herd: service.NewHerd(dependencies), Feed: service.NewFeed(dependencies), Milking: service.NewMilking(dependencies), Health: service.NewHealth(dependencies), Queries: service.NewQueries(dependencies)}
	readiness, err := healthcheck.New(time.Second)
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	if err := readiness.Register("database", store); err != nil {
		_ = store.Close()
		return nil, err
	}
	server := &http.Server{Addr: cfg.HTTPAddr, Handler: httpapi.Router(logger, readiness, services), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
	workerCtx, cancelWorker := context.WithCancel(context.Background())
	application := &App{config: cfg, logger: logger, store: store, server: server, worker: background, cancelWorker: cancelWorker}
	go func() {
		if err := background.Run(workerCtx); err != nil && !errors.Is(err, context.Canceled) {
			logger.Error("worker stopped", "error", err)
		}
	}()
	return application, nil
}

func (a *App) Run() error {
	a.logger.Info("pasture operations server starting", "address", a.server.Addr)
	err := a.server.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
func (a *App) Shutdown(ctx context.Context) error {
	a.cancelWorker()
	serverErr := a.server.Shutdown(ctx)
	storeErr := a.store.Close()
	return errors.Join(serverErr, storeErr)
}
