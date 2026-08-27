package sqlite

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/ports"
)

func openTestStore(t *testing.T) (*Store, context.Context) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	path := filepath.Join(t.TempDir(), "pasture-test.db")
	store, err := Open(ctx, path, 2*time.Second)
	if err != nil {
		t.Fatalf("Open(%s): %v", path, err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store, ctx
}

func testUser(t *testing.T, ctx context.Context, repos ports.Tx, username string, role domain.Role, now time.Time) domain.User {
	t.Helper()
	user, err := repos.Users().Create(ctx, domain.User{Username: username, PasswordHash: "not-used-in-repository-tests", Role: role, Active: true, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatalf("create user %s: %v", username, err)
	}
	return user
}

func testHerd(t *testing.T, ctx context.Context, repos ports.Tx, name string, capacity int, now time.Time) domain.Herd {
	t.Helper()
	herd, err := domain.NewHerd(name, capacity, now)
	if err != nil {
		t.Fatalf("NewHerd: %v", err)
	}
	herd, err = repos.Herds().Create(ctx, herd)
	if err != nil {
		t.Fatalf("create herd: %v", err)
	}
	return herd
}

func testAnimal(t *testing.T, ctx context.Context, repos ports.Tx, herd domain.Herd, tag string, now time.Time) domain.Animal {
	t.Helper()
	if err := repos.Herds().Reserve(ctx, herd.ID, herd.Version, now); err != nil {
		t.Fatalf("reserve herd capacity: %v", err)
	}
	animal, err := domain.NewAnimal(tag, tag, herd.ID, now.AddDate(-2, 0, 0), now)
	if err != nil {
		t.Fatalf("NewAnimal: %v", err)
	}
	animal, err = repos.Animals().Create(ctx, animal)
	if err != nil {
		t.Fatalf("create animal: %v", err)
	}
	return animal
}

func TestOpenAppliesAllVersionedMigrationsAndForeignKeys(t *testing.T) {
	store, ctx := openTestStore(t)
	wantTables := []string{
		"animals", "audit_events", "feed_allocations", "feed_plans", "health_cases",
		"herds", "idempotency_keys", "isolation_slots", "lactations", "milk_records",
		"milking_batches", "outbox_jobs", "schema_migrations", "sessions", "treatments", "users",
	}
	for _, table := range wantTables {
		var count int
		if err := store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&count); err != nil {
			t.Fatalf("query table %s: %v", table, err)
		}
		if count != 1 {
			t.Fatalf("table %s count = %d, want 1", table, count)
		}
	}
	var versions int
	if err := store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&versions); err != nil {
		t.Fatalf("count migrations: %v", err)
	}
	if versions != 5 {
		t.Fatalf("migration count = %d, want 5", versions)
	}
	if _, err := store.db.ExecContext(ctx, `INSERT INTO animals(tag,name,herd_id,birth_date,status,version,created_at,updated_at) VALUES('ORPHAN','',999,'2024-01-01T00:00:00Z','active',1,'2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')`); err == nil {
		t.Fatal("foreign key accepted animal with missing herd")
	}
}

func TestMigrationIsIdempotentAcrossReopen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "restart.db")
	first, err := Open(ctx, path, time.Second)
	if err != nil {
		t.Fatalf("first open: %v", err)
	}
	now := time.Date(2026, 8, 27, 10, 0, 0, 0, time.UTC)
	created := testHerd(t, ctx, first.Repositories(), "Restart Herd", 8, now)
	if err := first.Close(); err != nil {
		t.Fatalf("close first store: %v", err)
	}
	second, err := Open(ctx, path, time.Second)
	if err != nil {
		t.Fatalf("second open: %v", err)
	}
	defer second.Close()
	got, err := second.Repositories().Herds().ByID(ctx, created.ID)
	if err != nil {
		t.Fatalf("read herd after restart: %v", err)
	}
	if got.Name != created.Name || got.Capacity != created.Capacity || got.Version != created.Version {
		t.Fatalf("restarted herd = %+v, want %+v", got, created)
	}
	var versions int
	if err := second.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&versions); err != nil {
		t.Fatalf("count migrations after restart: %v", err)
	}
	if versions != 5 {
		t.Fatalf("migration count after restart = %d, want 5", versions)
	}
}

func TestWithinTxRollsBackEveryEntityOnFailure(t *testing.T) {
	store, ctx := openTestStore(t)
	now := time.Date(2026, 8, 27, 10, 0, 0, 0, time.UTC)
	forced := errors.New("forced audit failure")
	err := store.WithinTx(ctx, func(tx ports.Tx) error {
		herd, err := domain.NewHerd("Rollback Herd", 3, now)
		if err != nil {
			return err
		}
		if _, err := tx.Herds().Create(ctx, herd); err != nil {
			return err
		}
		return forced
	})
	if !errors.Is(err, forced) {
		t.Fatalf("transaction error = %v, want forced error", err)
	}
	items, total, err := store.Repositories().Herds().List(ctx, ports.Page{Limit: 10})
	if err != nil {
		t.Fatalf("list herds after rollback: %v", err)
	}
	if total != 0 || len(items) != 0 {
		t.Fatalf("rollback left herds: total=%d items=%+v", total, items)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	called := false
	if err := store.WithinTx(cancelled, func(ports.Tx) error { called = true; return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled transaction error = %v, want canceled", err)
	}
	if called {
		t.Fatal("cancelled transaction invoked operation")
	}
}

func TestConditionalCapacityUpdateAllowsExactlyOneConcurrentReservation(t *testing.T) {
	store, ctx := openTestStore(t)
	now := time.Date(2026, 8, 27, 11, 0, 0, 0, time.UTC)
	herd := testHerd(t, ctx, store.Repositories(), "Single Slot", 1, now)
	start := make(chan struct{})
	results := make(chan error, 2)
	var group sync.WaitGroup
	for range 2 {
		group.Add(1)
		go func() {
			defer group.Done()
			<-start
			results <- store.Repositories().Herds().Reserve(ctx, herd.ID, herd.Version, now)
		}()
	}
	close(start)
	group.Wait()
	close(results)
	var success, failure int
	for err := range results {
		if err == nil {
			success++
		} else {
			failure++
			if !errors.Is(err, apperr.ErrCapacity) && !errors.Is(err, apperr.ErrVersionConflict) {
				t.Fatalf("losing reservation error = %v", err)
			}
		}
	}
	if success != 1 || failure != 1 {
		t.Fatalf("reservations success=%d failure=%d, want 1/1", success, failure)
	}
	got, err := store.Repositories().Herds().ByID(ctx, herd.ID)
	if err != nil {
		t.Fatalf("read herd: %v", err)
	}
	if got.Occupancy != 1 || got.Version != herd.Version+1 {
		t.Fatalf("herd after race = %+v", got)
	}
}

func TestAnimalOptimisticUpdateRejectsStaleVersion(t *testing.T) {
	store, ctx := openTestStore(t)
	now := time.Date(2026, 8, 27, 11, 0, 0, 0, time.UTC)
	herd := testHerd(t, ctx, store.Repositories(), "Version Herd", 5, now)
	animal := testAnimal(t, ctx, store.Repositories(), herd, "VER-001", now)
	first := animal
	if err := first.Transition(domain.AnimalDry, now.Add(time.Minute)); err != nil {
		t.Fatalf("transition first copy: %v", err)
	}
	if err := store.Repositories().Animals().Update(ctx, first, animal.Version); err != nil {
		t.Fatalf("update first copy: %v", err)
	}
	stale := animal
	if err := stale.Transition(domain.AnimalIsolated, now.Add(time.Minute)); err != nil {
		t.Fatalf("transition stale copy: %v", err)
	}
	if err := store.Repositories().Animals().Update(ctx, stale, animal.Version); !errors.Is(err, apperr.ErrVersionConflict) {
		t.Fatalf("stale update error = %v, want version conflict", err)
	}
	got, err := store.Repositories().Animals().ByID(ctx, animal.ID)
	if err != nil {
		t.Fatalf("read animal: %v", err)
	}
	if got.Status != domain.AnimalDry || got.Version != first.Version {
		t.Fatalf("stale update changed record: %+v", got)
	}
}

func TestIdempotencyRepositoryCopiesResponseAndEnforcesIdentity(t *testing.T) {
	store, ctx := openTestStore(t)
	now := time.Date(2026, 8, 27, 12, 0, 0, 0, time.UTC)
	user := testUser(t, ctx, store.Repositories(), "idempotent-manager", domain.RoleManager, now)
	payload := json.RawMessage(`{"id":42,"tag":"COW-42"}`)
	record, err := store.Repositories().Idempotency().Save(ctx, domain.IdempotencyRecord{Scope: "animals.register", ActorID: user.ID, Key: "request-1", RequestHash: "hash-1", StatusCode: 201, Response: payload, ExpiresAt: now.Add(time.Hour), CreatedAt: now})
	if err != nil {
		t.Fatalf("save idempotency record: %v", err)
	}
	payload[2] = 'X'
	if string(record.Response) != `{"id":42,"tag":"COW-42"}` {
		t.Fatalf("saved response shares caller bytes: %s", record.Response)
	}
	loaded, err := store.Repositories().Idempotency().Find(ctx, "animals.register", user.ID, "request-1")
	if err != nil {
		t.Fatalf("find idempotency record: %v", err)
	}
	loaded.Response[2] = 'Y'
	again, err := store.Repositories().Idempotency().Find(ctx, "animals.register", user.ID, "request-1")
	if err != nil {
		t.Fatalf("find idempotency record again: %v", err)
	}
	if string(again.Response) != `{"id":42,"tag":"COW-42"}` {
		t.Fatalf("loaded response mutation polluted database: %s", again.Response)
	}
	if _, err := store.Repositories().Idempotency().Save(ctx, domain.IdempotencyRecord{Scope: "animals.register", ActorID: user.ID, Key: "request-1", RequestHash: "hash-2", StatusCode: 201, Response: []byte(`{}`), ExpiresAt: now.Add(time.Hour), CreatedAt: now}); !errors.Is(err, apperr.ErrConflict) {
		t.Fatalf("duplicate key error = %v, want conflict", err)
	}
}

func TestAuditFilteringUsesSamePredicateForItemsAndTotal(t *testing.T) {
	store, ctx := openTestStore(t)
	now := time.Date(2026, 8, 27, 13, 0, 0, 0, time.UTC)
	manager := testUser(t, ctx, store.Repositories(), "audit-manager", domain.RoleManager, now)
	vet := testUser(t, ctx, store.Repositories(), "audit-vet", domain.RoleVeterinarian, now)
	events := []domain.AuditEvent{
		{ActorID: manager.ID, Action: "animal.registered", ObjectType: "animal", ObjectID: "1", Result: "success", RequestID: "r1", Details: []byte(`{"tag":"A"}`), CreatedAt: now},
		{ActorID: manager.ID, Action: "animal.transferred", ObjectType: "animal", ObjectID: "1", Result: "success", RequestID: "r2", Details: []byte(`{"to":2}`), CreatedAt: now.Add(time.Minute)},
		{ActorID: vet.ID, Action: "health_case.triaged", ObjectType: "health_case", ObjectID: "8", Result: "success", RequestID: "r3", Details: []byte(`{"severity":"high"}`), CreatedAt: now.Add(2 * time.Minute)},
	}
	for _, event := range events {
		if _, err := store.Repositories().Audits().Append(ctx, event); err != nil {
			t.Fatalf("append audit: %v", err)
		}
	}
	filter := ports.AuditFilter{ActorID: manager.ID, ObjectType: "animal", Page: ports.Page{Limit: 1}}
	total, err := store.Repositories().Audits().Count(ctx, filter)
	if err != nil {
		t.Fatalf("count audits: %v", err)
	}
	items, err := store.Repositories().Audits().Page(ctx, filter)
	if err != nil {
		t.Fatalf("filter audits: %v", err)
	}
	if total != 2 || len(items) != 1 || items[0].Action != "animal.transferred" {
		t.Fatalf("filtered audits total=%d items=%+v", total, items)
	}
	from := now.Add(90 * time.Second)
	filter = ports.AuditFilter{From: &from, Page: ports.Page{Limit: 10}}
	total, err = store.Repositories().Audits().Count(ctx, filter)
	if err != nil {
		t.Fatalf("count audits by time: %v", err)
	}
	items, err = store.Repositories().Audits().Page(ctx, filter)
	if err != nil {
		t.Fatalf("filter audits by time: %v", err)
	}
	if total != 1 || len(items) != 1 || items[0].ActorID != vet.ID {
		t.Fatalf("time-filtered audits total=%d items=%+v", total, items)
	}
}

func TestOutboxClaimIsExclusiveAndExpiredLeaseRecovers(t *testing.T) {
	store, ctx := openTestStore(t)
	now := time.Date(2026, 8, 27, 14, 0, 0, 0, time.UTC)
	job, err := store.Repositories().Jobs().Enqueue(ctx, domain.OutboxJob{Kind: "health-alert", AggregateID: "9", Payload: []byte(`{"animal_id":9,"severity":"high"}`), Status: domain.JobPending, AvailableAt: now, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatalf("enqueue job: %v", err)
	}
	claimed, err := store.Repositories().Jobs().Claim(ctx, "worker-a", now.Add(time.Minute), now)
	if err != nil {
		t.Fatalf("claim job: %v", err)
	}
	if claimed.ID != job.ID || claimed.Status != domain.JobRunning || claimed.LeaseOwner != "worker-a" {
		t.Fatalf("claimed job = %+v", claimed)
	}
	if _, err := store.Repositories().Jobs().Claim(ctx, "worker-b", now.Add(time.Minute), now); !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("second claim error = %v, want not found", err)
	}
	recovered, err := store.Repositories().Jobs().RecoverExpired(ctx, now.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("recover expired jobs: %v", err)
	}
	if recovered != 1 {
		t.Fatalf("recovered jobs = %d, want 1", recovered)
	}
	reclaimed, err := store.Repositories().Jobs().Claim(ctx, "worker-b", now.Add(3*time.Minute), now.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("reclaim recovered job: %v", err)
	}
	if reclaimed.ID != job.ID || reclaimed.LeaseOwner != "worker-b" {
		t.Fatalf("reclaimed job = %+v", reclaimed)
	}
}

func TestRepositoryReadsAreSafeDuringConcurrentLists(t *testing.T) {
	store, ctx := openTestStore(t)
	now := time.Date(2026, 8, 27, 15, 0, 0, 0, time.UTC)
	for index := range 20 {
		testHerd(t, ctx, store.Repositories(), fmt.Sprintf("Concurrent-%02d", index), index+1, now)
	}
	var failures atomic.Int64
	var group sync.WaitGroup
	for range 8 {
		group.Add(1)
		go func() {
			defer group.Done()
			for range 10 {
				items, total, err := store.Repositories().Herds().List(ctx, ports.Page{Limit: 7})
				if err != nil || total != 20 || len(items) != 7 {
					failures.Add(1)
				}
			}
		}()
	}
	group.Wait()
	if failures.Load() != 0 {
		t.Fatalf("concurrent list failures = %d", failures.Load())
	}
}
