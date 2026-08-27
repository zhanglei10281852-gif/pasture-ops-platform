package service

import (
	"context"
	"math"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/ports"
)

type FeedService struct{ dependencies Dependencies }

func NewFeed(dependencies Dependencies) *FeedService { return &FeedService{dependencies: dependencies} }

type CreateFeedPlanCommand struct {
	HerdID      int64     `json:"herd_id"`
	ServiceDate time.Time `json:"service_date"`
	Formula     string    `json:"formula"`
	TotalKg     float64   `json:"total_kg"`
}

func (s *FeedService) CreatePlan(ctx context.Context, p domain.Principal, command CreateFeedPlanCommand) (domain.FeedPlan, error) {
	if err := p.Require(domain.RoleManager); err != nil {
		return domain.FeedPlan{}, err
	}
	plan, err := domain.NewFeedPlan(command.HerdID, command.ServiceDate, command.Formula, command.TotalKg, p.UserID, s.dependencies.Clock.Now())
	if err != nil {
		return domain.FeedPlan{}, err
	}
	var created domain.FeedPlan
	err = s.dependencies.Tx.WithinTx(ctx, func(tx ports.Tx) error {
		if _, err := tx.Herds().ByID(ctx, command.HerdID); err != nil {
			return err
		}
		var inner error
		created, inner = tx.Feeds().CreatePlan(ctx, plan)
		if inner != nil {
			return inner
		}
		return appendAudit(ctx, tx.Audits(), p.UserID, "feed_plan.created", "feed_plan", created.ID, map[string]any{"herd_id": created.HerdID, "service_date": created.ServiceDate}, created.CreatedAt)
	})
	return created, err
}

func (s *FeedService) Publish(ctx context.Context, p domain.Principal, id int64) (domain.FeedPlan, error) {
	if err := p.Require(domain.RoleManager); err != nil {
		return domain.FeedPlan{}, err
	}
	now := s.dependencies.Clock.Now()
	var updated domain.FeedPlan
	err := s.dependencies.Tx.WithinTx(ctx, func(tx ports.Tx) error {
		plan, err := tx.Feeds().PlanByID(ctx, id)
		if err != nil {
			return err
		}
		animals, _, err := tx.Animals().List(ctx, ports.AnimalFilter{HerdID: plan.HerdID, Status: domain.AnimalActive, Page: ports.Page{Limit: 200}})
		if err != nil {
			return err
		}
		eligible := animals
		offset := 200
		for len(animals) == 200 {
			animals, _, err = tx.Animals().List(ctx, ports.AnimalFilter{HerdID: plan.HerdID, Status: domain.AnimalActive, Page: ports.Page{Limit: 200, Offset: offset}})
			if err != nil {
				return err
			}
			eligible = append(eligible, animals...)
			offset += 200
		}
		expected := plan.Version
		if err := plan.Publish(len(eligible), now); err != nil {
			return err
		}
		allocations := make([]domain.FeedAllocation, 0, len(eligible))
		perAnimal := math.Round(plan.TotalKg/float64(len(eligible))*1000) / 1000
		for _, animal := range eligible {
			allocations = append(allocations, domain.FeedAllocation{FeedPlanID: plan.ID, AnimalID: animal.ID, AllocatedKg: perAnimal, CreatedAt: now})
		}
		if err := tx.Feeds().CreateAllocations(ctx, allocations); err != nil {
			return err
		}
		if err := tx.Feeds().UpdatePlan(ctx, plan, expected); err != nil {
			return err
		}
		if err := appendAudit(ctx, tx.Audits(), p.UserID, "feed_plan.published", "feed_plan", plan.ID, map[string]any{"allocations": len(allocations)}, now); err != nil {
			return err
		}
		updated = plan
		return nil
	})
	return updated, err
}

func (s *FeedService) Deliver(ctx context.Context, p domain.Principal, planID, animalID int64, kg float64) error {
	if err := p.Require(domain.RoleManager); err != nil {
		return err
	}
	if kg <= 0 {
		return apperr.Invalid("service.Feed.Deliver", "delivered amount must be positive")
	}
	now := s.dependencies.Clock.Now()
	return s.dependencies.Tx.WithinTx(ctx, func(tx ports.Tx) error {
		plan, err := tx.Feeds().PlanByID(ctx, planID)
		if err != nil {
			return err
		}
		if plan.Status != domain.FeedPublished {
			return apperr.Wrap(apperr.ErrIllegalState, "service.Feed.Deliver", "plan is not published", nil)
		}
		if err := tx.Feeds().MarkDelivered(ctx, planID, animalID, kg, now); err != nil {
			return err
		}
		return appendAudit(ctx, tx.Audits(), p.UserID, "feed.delivered", "feed_plan", planID, map[string]any{"animal_id": animalID, "kg": kg}, now)
	})
}

func (s *FeedService) Complete(ctx context.Context, p domain.Principal, id int64) (domain.FeedPlan, error) {
	if err := p.Require(domain.RoleManager); err != nil {
		return domain.FeedPlan{}, err
	}
	now := s.dependencies.Clock.Now()
	var updated domain.FeedPlan
	err := s.dependencies.Tx.WithinTx(ctx, func(tx ports.Tx) error {
		plan, err := tx.Feeds().PlanByID(ctx, id)
		if err != nil {
			return err
		}
		delivered, total, err := tx.Feeds().DeliveryCounts(ctx, id)
		if err != nil {
			return err
		}
		expected := plan.Version
		if err := plan.Complete(delivered, total, now); err != nil {
			return err
		}
		if err := tx.Feeds().UpdatePlan(ctx, plan, expected); err != nil {
			return err
		}
		if err := enqueue(ctx, tx.Jobs(), "feed-plan-completed", plan.ID, map[string]any{"herd_id": plan.HerdID, "service_date": plan.ServiceDate}, now); err != nil {
			return err
		}
		if err := appendAudit(ctx, tx.Audits(), p.UserID, "feed_plan.completed", "feed_plan", plan.ID, map[string]any{"delivered": delivered}, now); err != nil {
			return err
		}
		updated = plan
		return nil
	})
	return updated, err
}
