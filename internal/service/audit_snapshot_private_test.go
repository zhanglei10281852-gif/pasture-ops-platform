package service_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/ports"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/service"
)

type auditCounter interface {
	Count(context.Context, ports.AuditFilter) (int, error)
}

type auditPager interface {
	Page(context.Context, ports.AuditFilter) ([]domain.AuditEvent, error)
}

type auditLister interface {
	List(context.Context, ports.AuditFilter) ([]domain.AuditEvent, int, error)
}

type synchronizedAuditRepository struct {
	ports.AuditRepository
	readStarted  chan struct{}
	continueRead chan struct{}
	once         sync.Once
}

func (r *synchronizedAuditRepository) Count(ctx context.Context, filter ports.AuditFilter) (int, error) {
	total, err := any(r.AuditRepository).(auditCounter).Count(ctx, filter)
	if err == nil {
		r.pauseAfterRead()
	}
	return total, err
}

func (r *synchronizedAuditRepository) Page(ctx context.Context, filter ports.AuditFilter) ([]domain.AuditEvent, error) {
	return any(r.AuditRepository).(auditPager).Page(ctx, filter)
}

func (r *synchronizedAuditRepository) List(ctx context.Context, filter ports.AuditFilter) ([]domain.AuditEvent, int, error) {
	r.once.Do(func() { close(r.readStarted) })
	select {
	case <-ctx.Done():
		return nil, 0, ctx.Err()
	case <-r.continueRead:
	}
	if repository, ok := any(r.AuditRepository).(auditLister); ok {
		return repository.List(ctx, filter)
	}
	total, err := any(r.AuditRepository).(auditCounter).Count(ctx, filter)
	if err != nil {
		return nil, 0, err
	}
	items, err := any(r.AuditRepository).(auditPager).Page(ctx, filter)
	return items, total, err
}

func (r *synchronizedAuditRepository) pauseAfterRead() {
	r.once.Do(func() { close(r.readStarted) })
	<-r.continueRead
}

type synchronizedAuditTx struct {
	ports.Tx
	audits ports.AuditRepository
}

func (tx synchronizedAuditTx) Audits() ports.AuditRepository { return tx.audits }

func TestAuditPageUsesOneSnapshotDuringConcurrentAppend(t *testing.T) {
	fixture := newServiceFixture(t)
	repository := fixture.store.Repositories().Audits()
	base := fixture.clock.Now()
	filter := ports.AuditFilter{ActorID: fixture.manager.UserID, ObjectType: "animal", Page: ports.Page{Limit: 2}}
	for index, action := range []string{"animal.registered", "animal.transferred"} {
		_, err := repository.Append(fixture.ctx, domain.AuditEvent{
			ActorID: fixture.manager.UserID, Action: action, ObjectType: "animal",
			ObjectID: "31", Result: "success", RequestID: action,
			Details: []byte(`{"animal_id":31}`), CreatedAt: base.Add(time.Duration(index) * time.Minute),
		})
		if err != nil {
			t.Fatalf("append initial audit: %v", err)
		}
	}

	barrier := &synchronizedAuditRepository{
		AuditRepository: repository,
		readStarted:     make(chan struct{}),
		continueRead:    make(chan struct{}),
	}
	queries := service.NewQueries(service.Dependencies{
		Tx: fixture.store, Repos: synchronizedAuditTx{Tx: fixture.store.Repositories(), audits: barrier}, Clock: fixture.clock,
	})
	type queryResult struct {
		items []domain.AuditEvent
		total int
		err   error
	}
	result := make(chan queryResult, 1)
	go func() {
		items, total, err := queries.Audits(fixture.ctx, fixture.manager, filter)
		result <- queryResult{items: items, total: total, err: err}
	}()

	<-barrier.readStarted
	_, err := repository.Append(fixture.ctx, domain.AuditEvent{
		ActorID: fixture.manager.UserID, Action: "animal.sold", ObjectType: "animal",
		ObjectID: "31", Result: "success", RequestID: "animal.sold",
		Details: []byte(`{"animal_id":31}`), CreatedAt: base.Add(2 * time.Minute),
	})
	if err != nil {
		t.Fatalf("append concurrent audit: %v", err)
	}
	close(barrier.continueRead)

	got := <-result
	if got.err != nil {
		t.Fatalf("list audits: %v", got.err)
	}
	if got.total != 3 {
		t.Fatalf("audit response total = %d, want 3 records from the same snapshot; items = %+v", got.total, got.items)
	}
	if len(got.items) != 2 || got.items[0].Action != "animal.sold" || got.items[1].Action != "animal.transferred" {
		t.Fatalf("first audit page = %+v, want concurrent event followed by previous event", got.items)
	}
	stableQueries := service.NewQueries(service.Dependencies{Tx: fixture.store, Repos: fixture.store.Repositories(), Clock: fixture.clock})
	tail, tailTotal, err := stableQueries.Audits(fixture.ctx, fixture.manager, ports.AuditFilter{
		ActorID: fixture.manager.UserID, ObjectType: "animal", Page: ports.Page{Limit: 2, Offset: 2},
	})
	if err != nil {
		t.Fatalf("list audit tail: %v", err)
	}
	if tailTotal != 3 || len(tail) != 1 || tail[0].Action != "animal.registered" {
		t.Fatalf("audit tail total=%d items=%+v, want oldest record retained for export", tailTotal, tail)
	}
}
