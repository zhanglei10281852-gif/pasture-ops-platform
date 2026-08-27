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

var errSourceCapacityRelease = errors.New("source capacity release unavailable")

type transferFaultTransactor struct {
	base         ports.Transactor
	sourceHerdID int64
	failRelease  bool
}

func (t *transferFaultTransactor) WithinTx(ctx context.Context, operation func(ports.Tx) error) error {
	return t.base.WithinTx(ctx, func(tx ports.Tx) error {
		return operation(transferFaultTx{Tx: tx, sourceHerdID: t.sourceHerdID, failRelease: &t.failRelease})
	})
}

type transferFaultTx struct {
	ports.Tx
	sourceHerdID int64
	failRelease  *bool
}

func (t transferFaultTx) Herds() ports.HerdRepository {
	return transferFaultHerds{HerdRepository: t.Tx.Herds(), sourceHerdID: t.sourceHerdID, failRelease: t.failRelease}
}

type transferFaultHerds struct {
	ports.HerdRepository
	sourceHerdID int64
	failRelease  *bool
}

func (r transferFaultHerds) Release(ctx context.Context, id, version int64, now time.Time) error {
	if *r.failRelease && id == r.sourceHerdID {
		return errSourceCapacityRelease
	}
	return r.HerdRepository.Release(ctx, id, version, now)
}

func TestFailedTransferPreservesHerdCapacityAndCanRetry(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "transfer-capacity.db"), 2*time.Second)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	now := clock.NewFixed(time.Date(2026, 8, 27, 9, 0, 0, 0, time.UTC))
	baseDependencies := service.Dependencies{Tx: store, Repos: store.Repositories(), Clock: now}
	auth := service.NewAuth(baseDependencies, time.Hour)
	if _, err := auth.SeedUser(ctx, "transfer-manager", "transfer-manager-password", domain.RoleManager); err != nil {
		t.Fatalf("seed manager: %v", err)
	}
	login, err := auth.Login(ctx, "transfer-manager", "transfer-manager-password")
	if err != nil {
		t.Fatalf("login manager: %v", err)
	}

	baseHerds := service.NewHerd(baseDependencies)
	source, err := baseHerds.CreateHerd(ctx, login.Principal, "Source Herd", 2)
	if err != nil {
		t.Fatalf("create source herd: %v", err)
	}
	target, err := baseHerds.CreateHerd(ctx, login.Principal, "Target Herd", 1)
	if err != nil {
		t.Fatalf("create target herd: %v", err)
	}
	animal, err := baseHerds.RegisterAnimal(ctx, login.Principal, service.RegisterAnimalCommand{
		Tag: "MOVE-ROLLBACK-1", Name: "Hazel", HerdID: source.ID, BirthDate: now.Now().AddDate(-2, 0, 0),
	}, "transfer-capacity-animal")
	if err != nil {
		t.Fatalf("register animal: %v", err)
	}
	beforeSource, err := store.Repositories().Herds().ByID(ctx, source.ID)
	if err != nil {
		t.Fatalf("read source before transfer: %v", err)
	}
	beforeTarget, err := store.Repositories().Herds().ByID(ctx, target.ID)
	if err != nil {
		t.Fatalf("read target before transfer: %v", err)
	}

	faults := &transferFaultTransactor{base: store, sourceHerdID: source.ID, failRelease: true}
	herds := service.NewHerd(service.Dependencies{Tx: faults, Repos: store.Repositories(), Clock: now})
	command := service.TransferAnimalCommand{AnimalID: animal.ID, TargetHerdID: target.ID, Version: animal.Version}
	if _, err := herds.TransferAnimal(ctx, login.Principal, command); !errors.Is(err, errSourceCapacityRelease) {
		t.Fatalf("transfer error = %v, want source release failure", err)
	}

	afterSource, err := store.Repositories().Herds().ByID(ctx, source.ID)
	if err != nil {
		t.Fatalf("read source after failure: %v", err)
	}
	afterTarget, err := store.Repositories().Herds().ByID(ctx, target.ID)
	if err != nil {
		t.Fatalf("read target after failure: %v", err)
	}
	afterAnimal, err := store.Repositories().Animals().ByID(ctx, animal.ID)
	if err != nil {
		t.Fatalf("read animal after failure: %v", err)
	}
	if afterSource.Occupancy != beforeSource.Occupancy || afterSource.Version != beforeSource.Version {
		t.Fatalf("source herd changed after failed transfer: before=%+v after=%+v", beforeSource, afterSource)
	}
	if afterTarget.Occupancy != beforeTarget.Occupancy || afterTarget.Version != beforeTarget.Version {
		t.Fatalf("target capacity leaked after failed transfer: before=%+v after=%+v", beforeTarget, afterTarget)
	}
	if afterAnimal.HerdID != source.ID || afterAnimal.Version != animal.Version {
		t.Fatalf("animal moved after failed transfer: got=%+v", afterAnimal)
	}
	audits, total, err := store.Repositories().Audits().List(ctx, ports.AuditFilter{
		Action: "animal.transferred", ObjectType: "animal", ObjectID: "1", Page: ports.Page{Limit: 10},
	})
	if err != nil {
		t.Fatalf("list transfer audits: %v", err)
	}
	if total != 0 || len(audits) != 0 {
		t.Fatalf("failed transfer persisted audit: total=%d audits=%+v", total, audits)
	}

	faults.failRelease = false
	moved, err := herds.TransferAnimal(ctx, login.Principal, command)
	if err != nil {
		t.Fatalf("retry transfer after recovery: %v", err)
	}
	if moved.HerdID != target.ID || moved.Version != animal.Version+1 {
		t.Fatalf("retry transfer result = %+v", moved)
	}
	finalSource, err := store.Repositories().Herds().ByID(ctx, source.ID)
	if err != nil {
		t.Fatalf("read final source: %v", err)
	}
	finalTarget, err := store.Repositories().Herds().ByID(ctx, target.ID)
	if err != nil {
		t.Fatalf("read final target: %v", err)
	}
	if finalSource.Occupancy != 0 || finalTarget.Occupancy != 1 {
		t.Fatalf("final occupancies source=%d target=%d", finalSource.Occupancy, finalTarget.Occupancy)
	}
}
