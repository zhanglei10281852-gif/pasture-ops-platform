package sqlite

import (
	"context"
	"database/sql"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
)

type feedRepository struct{ q querier }

func (r feedRepository) CreatePlan(ctx context.Context, plan domain.FeedPlan) (domain.FeedPlan, error) {
	result, err := r.q.ExecContext(ctx, `INSERT INTO feed_plans(herd_id,service_date,formula,total_kg,status,version,created_by,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?)`, plan.HerdID, formatTime(plan.ServiceDate), plan.Formula, plan.TotalKg, plan.Status, plan.Version, plan.CreatedBy, formatTime(plan.CreatedAt), formatTime(plan.UpdatedAt))
	if err != nil {
		return domain.FeedPlan{}, mapError("sqlite.Feed.CreatePlan", err)
	}
	plan.ID, err = result.LastInsertId()
	return plan, mapError("sqlite.Feed.CreatePlan.lastID", err)
}

func (r feedRepository) PlanByID(ctx context.Context, id int64) (domain.FeedPlan, error) {
	return scanFeedPlan(r.q.QueryRowContext(ctx, `SELECT id,herd_id,service_date,formula,total_kg,status,version,created_by,created_at,updated_at FROM feed_plans WHERE id=?`, id))
}

func (r feedRepository) UpdatePlan(ctx context.Context, plan domain.FeedPlan, expected int64) error {
	result, err := r.q.ExecContext(ctx, `UPDATE feed_plans SET formula=?,total_kg=?,status=?,version=?,updated_at=? WHERE id=? AND version=?`, plan.Formula, plan.TotalKg, plan.Status, plan.Version, formatTime(plan.UpdatedAt), plan.ID, expected)
	if err != nil {
		return mapError("sqlite.Feed.UpdatePlan", err)
	}
	return rowsAffected("sqlite.Feed.UpdatePlan", result)
}

func (r feedRepository) CreateAllocations(ctx context.Context, allocations []domain.FeedAllocation) error {
	for _, allocation := range allocations {
		_, err := r.q.ExecContext(ctx, `INSERT INTO feed_allocations(feed_plan_id,animal_id,allocated_kg,delivered_kg,delivered_at,created_at) VALUES(?,?,?,?,?,?)`, allocation.FeedPlanID, allocation.AnimalID, allocation.AllocatedKg, allocation.DeliveredKg, nil, formatTime(allocation.CreatedAt))
		if err != nil {
			return mapError("sqlite.Feed.CreateAllocations", err)
		}
	}
	return nil
}

func (r feedRepository) Allocations(ctx context.Context, planID int64) ([]domain.FeedAllocation, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT id,feed_plan_id,animal_id,allocated_kg,delivered_kg,delivered_at,created_at FROM feed_allocations WHERE feed_plan_id=? ORDER BY animal_id`, planID)
	if err != nil {
		return nil, mapError("sqlite.Feed.Allocations", err)
	}
	defer rows.Close()
	items := []domain.FeedAllocation{}
	for rows.Next() {
		var item domain.FeedAllocation
		var delivered sql.NullString
		var created string
		if err := rows.Scan(&item.ID, &item.FeedPlanID, &item.AnimalID, &item.AllocatedKg, &item.DeliveredKg, &delivered, &created); err != nil {
			return nil, mapError("sqlite.Feed.Allocations.scan", err)
		}
		var parseErr error
		if item.DeliveredAt, parseErr = nullableTime(delivered); parseErr != nil {
			return nil, parseErr
		}
		if item.CreatedAt, parseErr = parseTime(created); parseErr != nil {
			return nil, parseErr
		}
		items = append(items, item)
	}
	return items, mapError("sqlite.Feed.Allocations.rows", rows.Err())
}

func (r feedRepository) MarkDelivered(ctx context.Context, planID, animalID int64, kg float64, now time.Time) error {
	result, err := r.q.ExecContext(ctx, `UPDATE feed_allocations SET delivered_kg=?,delivered_at=? WHERE feed_plan_id=? AND animal_id=? AND delivered_at IS NULL`, kg, formatTime(now), planID, animalID)
	if err != nil {
		return mapError("sqlite.Feed.MarkDelivered", err)
	}
	return rowsAffected("sqlite.Feed.MarkDelivered", result)
}

func (r feedRepository) DeliveryCounts(ctx context.Context, planID int64) (int, int, error) {
	var delivered, total int
	err := r.q.QueryRowContext(ctx, `SELECT SUM(CASE WHEN delivered_at IS NOT NULL THEN 1 ELSE 0 END),COUNT(*) FROM feed_allocations WHERE feed_plan_id=?`, planID).Scan(&delivered, &total)
	return delivered, total, mapError("sqlite.Feed.DeliveryCounts", err)
}

func scanFeedPlan(row rowScanner) (domain.FeedPlan, error) {
	var item domain.FeedPlan
	var serviceDate, created, updated string
	if err := row.Scan(&item.ID, &item.HerdID, &serviceDate, &item.Formula, &item.TotalKg, &item.Status, &item.Version, &item.CreatedBy, &created, &updated); err != nil {
		return domain.FeedPlan{}, mapError("sqlite.scanFeedPlan", err)
	}
	var err error
	if item.ServiceDate, err = parseTime(serviceDate); err != nil {
		return domain.FeedPlan{}, err
	}
	if item.CreatedAt, err = parseTime(created); err != nil {
		return domain.FeedPlan{}, err
	}
	if item.UpdatedAt, err = parseTime(updated); err != nil {
		return domain.FeedPlan{}, err
	}
	return item, nil
}
