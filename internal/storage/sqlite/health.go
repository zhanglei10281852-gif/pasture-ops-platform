package sqlite

import (
	"context"
	"database/sql"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/ports"
)

type healthRepository struct{ q querier }

func (r healthRepository) CreateCase(ctx context.Context, item domain.HealthCase) (domain.HealthCase, error) {
	result, err := r.q.ExecContext(ctx, `INSERT INTO health_cases(animal_id,summary,severity,status,assigned_vet,version,opened_by,resolved_at,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?)`, item.AnimalID, item.Summary, item.Severity, item.Status, nil, item.Version, item.OpenedBy, nil, formatTime(item.CreatedAt), formatTime(item.UpdatedAt))
	if err != nil {
		return domain.HealthCase{}, mapError("sqlite.Health.CreateCase", err)
	}
	item.ID, err = result.LastInsertId()
	return item, mapError("sqlite.Health.CreateCase.lastID", err)
}
func (r healthRepository) CaseByID(ctx context.Context, id int64) (domain.HealthCase, error) {
	return scanHealthCase(r.q.QueryRowContext(ctx, healthCaseSelect+` WHERE id=?`, id))
}

const healthCaseSelect = `SELECT id,animal_id,summary,severity,status,assigned_vet,version,opened_by,resolved_at,created_at,updated_at FROM health_cases`

func (r healthRepository) UpdateCase(ctx context.Context, item domain.HealthCase, expected int64) error {
	var vet, resolved any
	if item.AssignedVet != nil {
		vet = *item.AssignedVet
	}
	if item.ResolvedAt != nil {
		resolved = formatTime(*item.ResolvedAt)
	}
	result, err := r.q.ExecContext(ctx, `UPDATE health_cases SET summary=?,severity=?,status=?,assigned_vet=?,version=?,resolved_at=?,updated_at=? WHERE id=? AND version=?`, item.Summary, item.Severity, item.Status, vet, item.Version, resolved, formatTime(item.UpdatedAt), item.ID, expected)
	if err != nil {
		return mapError("sqlite.Health.UpdateCase", err)
	}
	return rowsAffected("sqlite.Health.UpdateCase", result)
}
func (r healthRepository) OpenCountForAnimal(ctx context.Context, animalID int64) (int, error) {
	var count int
	err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM health_cases WHERE animal_id=? AND status!='resolved'`, animalID).Scan(&count)
	return count, mapError("sqlite.Health.OpenCountForAnimal", err)
}
func (r healthRepository) CreateTreatment(ctx context.Context, item domain.Treatment) (domain.Treatment, error) {
	result, err := r.q.ExecContext(ctx, `INSERT INTO treatments(health_case_id,instruction,scheduled_at,completed_at,completed_by,outcome,version,created_at) VALUES(?,?,?,?,?,?,?,?)`, item.HealthCaseID, item.Instruction, formatTime(item.ScheduledAt), nil, nil, item.Outcome, item.Version, formatTime(item.CreatedAt))
	if err != nil {
		return domain.Treatment{}, mapError("sqlite.Health.CreateTreatment", err)
	}
	item.ID, err = result.LastInsertId()
	return item, mapError("sqlite.Health.CreateTreatment.lastID", err)
}
func (r healthRepository) TreatmentByID(ctx context.Context, id int64) (domain.Treatment, error) {
	return scanTreatment(r.q.QueryRowContext(ctx, `SELECT id,health_case_id,instruction,scheduled_at,completed_at,completed_by,outcome,version,created_at FROM treatments WHERE id=?`, id))
}
func (r healthRepository) UpdateTreatment(ctx context.Context, item domain.Treatment, expected int64) error {
	var completed, by any
	if item.CompletedAt != nil {
		completed = formatTime(*item.CompletedAt)
	}
	if item.CompletedBy != nil {
		by = *item.CompletedBy
	}
	result, err := r.q.ExecContext(ctx, `UPDATE treatments SET instruction=?,scheduled_at=?,completed_at=?,completed_by=?,outcome=?,version=? WHERE id=? AND version=?`, item.Instruction, formatTime(item.ScheduledAt), completed, by, item.Outcome, item.Version, item.ID, expected)
	if err != nil {
		return mapError("sqlite.Health.UpdateTreatment", err)
	}
	return rowsAffected("sqlite.Health.UpdateTreatment", result)
}
func (r healthRepository) IncompleteTreatmentCount(ctx context.Context, caseID int64) (int, error) {
	var count int
	err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM treatments WHERE health_case_id=? AND completed_at IS NULL`, caseID).Scan(&count)
	return count, mapError("sqlite.Health.IncompleteTreatmentCount", err)
}
func scanHealthCase(row rowScanner) (domain.HealthCase, error) {
	var item domain.HealthCase
	var vet sql.NullInt64
	var resolved sql.NullString
	var created, updated string
	if err := row.Scan(&item.ID, &item.AnimalID, &item.Summary, &item.Severity, &item.Status, &vet, &item.Version, &item.OpenedBy, &resolved, &created, &updated); err != nil {
		return domain.HealthCase{}, mapError("sqlite.scanHealthCase", err)
	}
	if vet.Valid {
		v := vet.Int64
		item.AssignedVet = &v
	}
	var err error
	if item.ResolvedAt, err = nullableTime(resolved); err != nil {
		return domain.HealthCase{}, err
	}
	if item.CreatedAt, err = parseTime(created); err != nil {
		return domain.HealthCase{}, err
	}
	if item.UpdatedAt, err = parseTime(updated); err != nil {
		return domain.HealthCase{}, err
	}
	return item, nil
}
func scanTreatment(row rowScanner) (domain.Treatment, error) {
	var item domain.Treatment
	var completed sql.NullString
	var by sql.NullInt64
	var scheduled, created string
	if err := row.Scan(&item.ID, &item.HealthCaseID, &item.Instruction, &scheduled, &completed, &by, &item.Outcome, &item.Version, &created); err != nil {
		return domain.Treatment{}, mapError("sqlite.scanTreatment", err)
	}
	var err error
	if item.ScheduledAt, err = parseTime(scheduled); err != nil {
		return domain.Treatment{}, err
	}
	if item.CompletedAt, err = nullableTime(completed); err != nil {
		return domain.Treatment{}, err
	}
	if by.Valid {
		v := by.Int64
		item.CompletedBy = &v
	}
	if item.CreatedAt, err = parseTime(created); err != nil {
		return domain.Treatment{}, err
	}
	return item, nil
}

type isolationRepository struct{ q querier }

func (r isolationRepository) CreateSlot(ctx context.Context, item domain.IsolationSlot) (domain.IsolationSlot, error) {
	result, err := r.q.ExecContext(ctx, `INSERT INTO isolation_slots(code,animal_id,assigned_at,released_at,version,created_at,updated_at) VALUES(?,?,?,?,?,?,?)`, item.Code, nil, nil, nil, item.Version, formatTime(item.CreatedAt), formatTime(item.UpdatedAt))
	if err != nil {
		return domain.IsolationSlot{}, mapError("sqlite.Isolation.CreateSlot", err)
	}
	item.ID, err = result.LastInsertId()
	return item, mapError("sqlite.Isolation.CreateSlot.lastID", err)
}
func (r isolationRepository) SlotByID(ctx context.Context, id int64) (domain.IsolationSlot, error) {
	return scanIsolation(r.q.QueryRowContext(ctx, isolationSelect+` WHERE id=?`, id))
}

const isolationSelect = `SELECT id,code,animal_id,assigned_at,released_at,version,created_at,updated_at FROM isolation_slots`

func (r isolationRepository) AssignAvailable(ctx context.Context, animalID int64, now time.Time) (domain.IsolationSlot, error) {
	row := r.q.QueryRowContext(ctx, `UPDATE isolation_slots SET animal_id=?,assigned_at=?,released_at=NULL,version=version+1,updated_at=? WHERE id=(SELECT id FROM isolation_slots WHERE animal_id IS NULL ORDER BY code LIMIT 1) AND animal_id IS NULL RETURNING id,code,animal_id,assigned_at,released_at,version,created_at,updated_at`, animalID, formatTime(now), formatTime(now))
	return scanIsolation(row)
}
func (r isolationRepository) Release(ctx context.Context, id, animalID int64, now time.Time) error {
	result, err := r.q.ExecContext(ctx, `UPDATE isolation_slots SET animal_id=NULL,released_at=?,version=version+1,updated_at=? WHERE id=? AND animal_id=?`, formatTime(now), formatTime(now), id, animalID)
	if err != nil {
		return mapError("sqlite.Isolation.Release", err)
	}
	return rowsAffected("sqlite.Isolation.Release", result)
}
func (r isolationRepository) OccupiedByAnimal(ctx context.Context, animalID int64) (domain.IsolationSlot, error) {
	return scanIsolation(r.q.QueryRowContext(ctx, isolationSelect+` WHERE animal_id=?`, animalID))
}
func (r isolationRepository) List(ctx context.Context, page ports.Page) ([]domain.IsolationSlot, int, error) {
	page = page.Normalize()
	var total int
	if err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM isolation_slots`).Scan(&total); err != nil {
		return nil, 0, mapError("sqlite.Isolation.List.count", err)
	}
	rows, err := r.q.QueryContext(ctx, isolationSelect+` ORDER BY code LIMIT ? OFFSET ?`, page.Limit, page.Offset)
	if err != nil {
		return nil, 0, mapError("sqlite.Isolation.List", err)
	}
	defer rows.Close()
	items := []domain.IsolationSlot{}
	for rows.Next() {
		item, err := scanIsolation(rows)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, item)
	}
	return items, total, mapError("sqlite.Isolation.List.rows", rows.Err())
}
func scanIsolation(row rowScanner) (domain.IsolationSlot, error) {
	var item domain.IsolationSlot
	var animal sql.NullInt64
	var assigned, released sql.NullString
	var created, updated string
	if err := row.Scan(&item.ID, &item.Code, &animal, &assigned, &released, &item.Version, &created, &updated); err != nil {
		return domain.IsolationSlot{}, mapError("sqlite.scanIsolation", err)
	}
	if animal.Valid {
		v := animal.Int64
		item.AnimalID = &v
	}
	var err error
	if item.AssignedAt, err = nullableTime(assigned); err != nil {
		return domain.IsolationSlot{}, err
	}
	if item.ReleasedAt, err = nullableTime(released); err != nil {
		return domain.IsolationSlot{}, err
	}
	if item.CreatedAt, err = parseTime(created); err != nil {
		return domain.IsolationSlot{}, err
	}
	if item.UpdatedAt, err = parseTime(updated); err != nil {
		return domain.IsolationSlot{}, err
	}
	return item, nil
}
