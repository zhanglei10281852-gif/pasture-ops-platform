package domain

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
)

type FeedPlanStatus string

const (
	FeedDraft     FeedPlanStatus = "draft"
	FeedPublished FeedPlanStatus = "published"
	FeedCompleted FeedPlanStatus = "completed"
	FeedCancelled FeedPlanStatus = "cancelled"
)

type FeedPlan struct {
	ID          int64          `json:"id"`
	HerdID      int64          `json:"herd_id"`
	ServiceDate time.Time      `json:"service_date"`
	Formula     string         `json:"formula"`
	TotalKg     float64        `json:"total_kg"`
	Status      FeedPlanStatus `json:"status"`
	Version     int64          `json:"version"`
	CreatedBy   int64          `json:"created_by"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
}

type FeedAllocation struct {
	ID          int64      `json:"id"`
	FeedPlanID  int64      `json:"feed_plan_id"`
	AnimalID    int64      `json:"animal_id"`
	AllocatedKg float64    `json:"allocated_kg"`
	DeliveredKg float64    `json:"delivered_kg"`
	DeliveredAt *time.Time `json:"delivered_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
}

type FeedPublication struct {
	Plan        FeedPlan
	Allocations []FeedAllocation
	Version     int64
}

func PrepareFeedPublication(plan FeedPlan, animals []Animal, now time.Time) (FeedPublication, error) {
	expected := plan.Version
	if err := plan.Publish(len(animals), now); err != nil {
		return FeedPublication{}, err
	}
	perAnimal := math.Round(plan.TotalKg/float64(len(animals))*1000) / 1000
	allocations := make([]FeedAllocation, 0, len(animals))
	for _, animal := range animals {
		allocations = append(allocations, FeedAllocation{FeedPlanID: plan.ID, AnimalID: animal.ID, AllocatedKg: perAnimal, CreatedAt: now})
	}
	return FeedPublication{Plan: plan, Allocations: allocations, Version: expected}, nil
}

func NewFeedPlan(herdID int64, date time.Time, formula string, totalKg float64, actorID int64, now time.Time) (FeedPlan, error) {
	formula = strings.TrimSpace(formula)
	if herdID <= 0 || actorID <= 0 {
		return FeedPlan{}, apperr.Invalid("domain.NewFeedPlan", "herd and actor are required")
	}
	if date.IsZero() {
		return FeedPlan{}, apperr.Invalid("domain.NewFeedPlan", "service date is required")
	}
	if len(formula) < 3 || len(formula) > 200 {
		return FeedPlan{}, apperr.Invalid("domain.NewFeedPlan", "formula must contain 3 to 200 characters")
	}
	if totalKg <= 0 || totalKg > 500000 {
		return FeedPlan{}, apperr.Invalid("domain.NewFeedPlan", "total feed must be positive and within operating range")
	}
	return FeedPlan{HerdID: herdID, ServiceDate: dayUTC(date), Formula: formula, TotalKg: totalKg, Status: FeedDraft, Version: 1, CreatedBy: actorID, CreatedAt: now.UTC(), UpdatedAt: now.UTC()}, nil
}

func (p *FeedPlan) Publish(memberCount int, now time.Time) error {
	if p.Status != FeedDraft {
		return apperr.Wrap(apperr.ErrIllegalState, "domain.FeedPlan.Publish", fmt.Sprintf("cannot publish plan in %s", p.Status), nil)
	}
	if memberCount <= 0 {
		return apperr.Wrap(apperr.ErrConflict, "domain.FeedPlan.Publish", "herd has no eligible animals", nil)
	}
	if p.TotalKg/float64(memberCount) < 0.5 {
		return apperr.Wrap(apperr.ErrConflict, "domain.FeedPlan.Publish", "allocation per animal is below safe minimum", nil)
	}
	p.Status = FeedPublished
	p.Version++
	p.UpdatedAt = now.UTC()
	return nil
}

func (p *FeedPlan) Complete(delivered, expected int, now time.Time) error {
	if p.Status != FeedPublished {
		return apperr.Wrap(apperr.ErrIllegalState, "domain.FeedPlan.Complete", "only published plans can complete", nil)
	}
	if expected == 0 || delivered != expected {
		return apperr.Wrap(apperr.ErrConflict, "domain.FeedPlan.Complete", "every allocation must be delivered", nil)
	}
	p.Status = FeedCompleted
	p.Version++
	p.UpdatedAt = now.UTC()
	return nil
}

func (p *FeedPlan) Cancel(now time.Time) error {
	if p.Status != FeedDraft && p.Status != FeedPublished {
		return apperr.Wrap(apperr.ErrIllegalState, "domain.FeedPlan.Cancel", "plan cannot be cancelled", nil)
	}
	p.Status = FeedCancelled
	p.Version++
	p.UpdatedAt = now.UTC()
	return nil
}

func dayUTC(value time.Time) time.Time {
	year, month, day := value.UTC().Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}
