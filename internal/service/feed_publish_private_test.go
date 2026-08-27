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

var errFeedAllocationWrite = errors.New("feed allocation persistence unavailable")

type feedPublishFaultTransactor struct {
	base        ports.Transactor
	failAtCall  int
	createCalls int
}

func (t *feedPublishFaultTransactor) WithinTx(ctx context.Context, operation func(ports.Tx) error) error {
	return t.base.WithinTx(ctx, func(tx ports.Tx) error {
		return operation(feedPublishFaultTx{Tx: tx, owner: t})
	})
}

type feedPublishFaultTx struct {
	ports.Tx
	owner *feedPublishFaultTransactor
}

func (t feedPublishFaultTx) Feeds() ports.FeedRepository {
	return feedPublishFaultFeeds{FeedRepository: t.Tx.Feeds(), owner: t.owner}
}

type feedPublishFaultFeeds struct {
	ports.FeedRepository
	owner *feedPublishFaultTransactor
}

func (r feedPublishFaultFeeds) CreateAllocations(ctx context.Context, allocations []domain.FeedAllocation) error {
	r.owner.createCalls++
	if r.owner.failAtCall > 0 && r.owner.createCalls == r.owner.failAtCall {
		return errFeedAllocationWrite
	}
	return r.FeedRepository.CreateAllocations(ctx, allocations)
}

func TestFeedPublishFailureLeavesNoAllocationsAndCanRetry(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "feed-publish.db"), 2*time.Second)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	now := clock.NewFixed(time.Date(2026, 8, 27, 6, 0, 0, 0, time.UTC))
	baseDependencies := service.Dependencies{Tx: store, Repos: store.Repositories(), Clock: now}
	auth := service.NewAuth(baseDependencies, time.Hour)
	if _, err := auth.SeedUser(ctx, "feed-manager", "feed-manager-password", domain.RoleManager); err != nil {
		t.Fatalf("seed manager: %v", err)
	}
	login, err := auth.Login(ctx, "feed-manager", "feed-manager-password")
	if err != nil {
		t.Fatalf("login manager: %v", err)
	}

	herds := service.NewHerd(baseDependencies)
	herd, err := herds.CreateHerd(ctx, login.Principal, "Feed Publish Herd", 3)
	if err != nil {
		t.Fatalf("create herd: %v", err)
	}
	for index, tag := range []string{"FEED-PUBLISH-1", "FEED-PUBLISH-2"} {
		if _, err := herds.RegisterAnimal(ctx, login.Principal, service.RegisterAnimalCommand{
			Tag: tag, Name: "Feed Animal", HerdID: herd.ID, BirthDate: now.Now().AddDate(-2-index, 0, 0),
		}, "feed-publish-animal-"+tag); err != nil {
			t.Fatalf("register animal %s: %v", tag, err)
		}
	}

	baseFeed := service.NewFeed(baseDependencies)
	plan, err := baseFeed.CreatePlan(ctx, login.Principal, service.CreateFeedPlanCommand{
		HerdID: herd.ID, ServiceDate: now.Now(), Formula: "balanced-morning-ration", TotalKg: 24,
	})
	if err != nil {
		t.Fatalf("create feed plan: %v", err)
	}

	faults := &feedPublishFaultTransactor{base: store, failAtCall: 2}
	feed := service.NewFeed(service.Dependencies{Tx: faults, Repos: store.Repositories(), Clock: now})
	if _, err := feed.Publish(ctx, login.Principal, plan.ID); !errors.Is(err, errFeedAllocationWrite) {
		t.Fatalf("publish error = %v, want allocation persistence failure", err)
	}
	afterFailure, err := store.Repositories().Feeds().PlanByID(ctx, plan.ID)
	if err != nil {
		t.Fatalf("read plan after failure: %v", err)
	}
	if afterFailure.Status != domain.FeedDraft || afterFailure.Version != plan.Version {
		t.Fatalf("failed publish changed plan: before=%+v after=%+v", plan, afterFailure)
	}
	allocations, err := store.Repositories().Feeds().Allocations(ctx, plan.ID)
	if err != nil {
		t.Fatalf("read allocations after failure: %v", err)
	}
	if len(allocations) != 0 {
		t.Fatalf("failed publish left partial allocations: %+v", allocations)
	}
	audits, total, err := store.Repositories().Audits().List(ctx, ports.AuditFilter{
		Action: "feed_plan.published", ObjectType: "feed_plan", Page: ports.Page{Limit: 10},
	})
	if err != nil {
		t.Fatalf("list publish audits: %v", err)
	}
	if total != 0 || len(audits) != 0 {
		t.Fatalf("failed publish persisted audit: total=%d audits=%+v", total, audits)
	}

	faults.failAtCall = 0
	published, err := feed.Publish(ctx, login.Principal, plan.ID)
	if err != nil {
		t.Fatalf("retry publish after recovery: %v", err)
	}
	if published.Status != domain.FeedPublished || published.Version != plan.Version+1 {
		t.Fatalf("retry publish result = %+v", published)
	}
	finalAllocations, err := store.Repositories().Feeds().Allocations(ctx, plan.ID)
	if err != nil {
		t.Fatalf("read final allocations: %v", err)
	}
	if len(finalAllocations) != 2 {
		t.Fatalf("final allocation count = %d, want 2", len(finalAllocations))
	}
}
