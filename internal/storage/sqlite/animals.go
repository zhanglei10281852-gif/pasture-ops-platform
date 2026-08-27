package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/ports"
)

type herdRepository struct{ q querier }

func (r herdRepository) Create(ctx context.Context, herd domain.Herd) (domain.Herd, error) {
	result, err := r.q.ExecContext(ctx, `INSERT INTO herds(name,capacity,occupancy,version,created_at,updated_at) VALUES(?,?,?,?,?,?)`, herd.Name, herd.Capacity, herd.Occupancy, herd.Version, formatTime(herd.CreatedAt), formatTime(herd.UpdatedAt))
	if err != nil {
		return domain.Herd{}, mapError("sqlite.Herd.Create", err)
	}
	herd.ID, err = result.LastInsertId()
	return herd, mapError("sqlite.Herd.Create.lastID", err)
}

func (r herdRepository) ByID(ctx context.Context, id int64) (domain.Herd, error) {
	return scanHerd(r.q.QueryRowContext(ctx, `SELECT id,name,capacity,occupancy,version,created_at,updated_at FROM herds WHERE id=?`, id))
}

func (r herdRepository) List(ctx context.Context, page ports.Page) ([]domain.Herd, int, error) {
	page = page.Normalize()
	var total int
	if err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM herds`).Scan(&total); err != nil {
		return nil, 0, mapError("sqlite.Herd.List.count", err)
	}
	rows, err := r.q.QueryContext(ctx, `SELECT id,name,capacity,occupancy,version,created_at,updated_at FROM herds ORDER BY name LIMIT ? OFFSET ?`, page.Limit, page.Offset)
	if err != nil {
		return nil, 0, mapError("sqlite.Herd.List", err)
	}
	defer rows.Close()
	items := []domain.Herd{}
	for rows.Next() {
		item, err := scanHerd(rows)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, item)
	}
	return items, total, mapError("sqlite.Herd.List.rows", rows.Err())
}

func (r herdRepository) Reserve(ctx context.Context, id, version int64, now time.Time) error {
	result, err := r.q.ExecContext(ctx, `UPDATE herds SET occupancy=occupancy+1,version=version+1,updated_at=? WHERE id=? AND version=? AND occupancy<capacity`, formatTime(now), id, version)
	if err != nil {
		return mapError("sqlite.Herd.Reserve", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return mapError("sqlite.Herd.Reserve.count", err)
	}
	if count == 0 {
		var capacity, occupancy int
		var current int64
		if scanErr := r.q.QueryRowContext(ctx, `SELECT capacity,occupancy,version FROM herds WHERE id=?`, id).Scan(&capacity, &occupancy, &current); scanErr != nil {
			return mapError("sqlite.Herd.Reserve.read", scanErr)
		}
		if occupancy >= capacity {
			return apperr.Wrap(apperr.ErrCapacity, "sqlite.Herd.Reserve", "herd capacity is exhausted", nil)
		}
		return apperr.Wrap(apperr.ErrVersionConflict, "sqlite.Herd.Reserve", fmt.Sprintf("expected version %d, current version %d", version, current), nil)
	}
	return nil
}

func (r herdRepository) Release(ctx context.Context, id, version int64, now time.Time) error {
	result, err := r.q.ExecContext(ctx, `UPDATE herds SET occupancy=occupancy-1,version=version+1,updated_at=? WHERE id=? AND version=? AND occupancy>0`, formatTime(now), id, version)
	if err != nil {
		return mapError("sqlite.Herd.Release", err)
	}
	return rowsAffected("sqlite.Herd.Release", result)
}

func (r herdRepository) Update(ctx context.Context, herd domain.Herd, expected int64) error {
	result, err := r.q.ExecContext(ctx, `UPDATE herds SET name=?,capacity=?,occupancy=?,version=?,updated_at=? WHERE id=? AND version=?`, herd.Name, herd.Capacity, herd.Occupancy, herd.Version, formatTime(herd.UpdatedAt), herd.ID, expected)
	if err != nil {
		return mapError("sqlite.Herd.Update", err)
	}
	return rowsAffected("sqlite.Herd.Update", result)
}

func scanHerd(row rowScanner) (domain.Herd, error) {
	var herd domain.Herd
	var created, updated string
	if err := row.Scan(&herd.ID, &herd.Name, &herd.Capacity, &herd.Occupancy, &herd.Version, &created, &updated); err != nil {
		return domain.Herd{}, mapError("sqlite.scanHerd", err)
	}
	var err error
	if herd.CreatedAt, err = parseTime(created); err != nil {
		return domain.Herd{}, err
	}
	if herd.UpdatedAt, err = parseTime(updated); err != nil {
		return domain.Herd{}, err
	}
	return herd, nil
}

type animalRepository struct{ q querier }

func (r animalRepository) Create(ctx context.Context, animal domain.Animal) (domain.Animal, error) {
	result, err := r.q.ExecContext(ctx, `INSERT INTO animals(tag,name,herd_id,birth_date,status,version,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?)`, animal.Tag, animal.Name, animal.HerdID, formatTime(animal.BirthDate), animal.Status, animal.Version, formatTime(animal.CreatedAt), formatTime(animal.UpdatedAt))
	if err != nil {
		return domain.Animal{}, mapError("sqlite.Animal.Create", err)
	}
	animal.ID, err = result.LastInsertId()
	return animal, mapError("sqlite.Animal.Create.lastID", err)
}

func (r animalRepository) ByID(ctx context.Context, id int64) (domain.Animal, error) {
	return scanAnimal(r.q.QueryRowContext(ctx, animalSelect+` WHERE id=?`, id))
}

func (r animalRepository) ByTag(ctx context.Context, tag string) (domain.Animal, error) {
	return scanAnimal(r.q.QueryRowContext(ctx, animalSelect+` WHERE tag=?`, strings.ToUpper(strings.TrimSpace(tag))))
}

const animalSelect = `SELECT id,tag,name,herd_id,birth_date,status,version,created_at,updated_at FROM animals`

func (r animalRepository) List(ctx context.Context, filter ports.AnimalFilter) ([]domain.Animal, int, error) {
	filter.Page = filter.Page.Normalize()
	clauses := []string{"1=1"}
	args := []any{}
	if filter.HerdID > 0 {
		clauses = append(clauses, "herd_id=?")
		args = append(args, filter.HerdID)
	}
	if filter.Status != "" {
		clauses = append(clauses, "status=?")
		args = append(args, filter.Status)
	}
	if query := strings.TrimSpace(filter.Query); query != "" {
		clauses = append(clauses, "(tag LIKE ? OR name LIKE ?)")
		like := "%" + query + "%"
		args = append(args, like, like)
	}
	where := strings.Join(clauses, " AND ")
	var total int
	if err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM animals WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, mapError("sqlite.Animal.List.count", err)
	}
	queryArgs := append(append([]any{}, args...), filter.Page.Limit, filter.Page.Offset)
	rows, err := r.q.QueryContext(ctx, animalSelect+` WHERE `+where+` ORDER BY tag LIMIT ? OFFSET ?`, queryArgs...)
	if err != nil {
		return nil, 0, mapError("sqlite.Animal.List", err)
	}
	defer rows.Close()
	items := []domain.Animal{}
	for rows.Next() {
		item, err := scanAnimal(rows)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, item)
	}
	return items, total, mapError("sqlite.Animal.List.rows", rows.Err())
}

func (r animalRepository) Update(ctx context.Context, animal domain.Animal, expected int64) error {
	result, err := r.q.ExecContext(ctx, `UPDATE animals SET name=?,herd_id=?,status=?,version=?,updated_at=? WHERE id=? AND version=?`, animal.Name, animal.HerdID, animal.Status, animal.Version, formatTime(animal.UpdatedAt), animal.ID, expected)
	if err != nil {
		return mapError("sqlite.Animal.Update", err)
	}
	return rowsAffected("sqlite.Animal.Update", result)
}

func (r animalRepository) EligibleForMilking(ctx context.Context, herdID int64) ([]domain.Animal, error) {
	rows, err := r.q.QueryContext(ctx, animalSelect+` a WHERE a.herd_id=? AND a.status='active' AND EXISTS (SELECT 1 FROM lactations l WHERE l.animal_id=a.id AND l.status='open') AND NOT EXISTS (SELECT 1 FROM health_cases h WHERE h.animal_id=a.id AND h.status!='resolved' AND h.severity IN ('high','critical')) ORDER BY a.tag`, herdID)
	if err != nil {
		return nil, mapError("sqlite.Animal.EligibleForMilking", err)
	}
	defer rows.Close()
	items := []domain.Animal{}
	for rows.Next() {
		item, err := scanAnimal(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, mapError("sqlite.Animal.EligibleForMilking.rows", rows.Err())
}

func scanAnimal(row rowScanner) (domain.Animal, error) {
	var animal domain.Animal
	var birth, created, updated string
	if err := row.Scan(&animal.ID, &animal.Tag, &animal.Name, &animal.HerdID, &birth, &animal.Status, &animal.Version, &created, &updated); err != nil {
		return domain.Animal{}, mapError("sqlite.scanAnimal", err)
	}
	var err error
	if animal.BirthDate, err = parseTime(birth); err != nil {
		return domain.Animal{}, err
	}
	if animal.CreatedAt, err = parseTime(created); err != nil {
		return domain.Animal{}, err
	}
	if animal.UpdatedAt, err = parseTime(updated); err != nil {
		return domain.Animal{}, err
	}
	return animal, nil
}

type lactationRepository struct{ q querier }

func (r lactationRepository) Create(ctx context.Context, lactation domain.Lactation) (domain.Lactation, error) {
	result, err := r.q.ExecContext(ctx, `INSERT INTO lactations(animal_id,calved_at,dried_at,closed_at,status,version,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?)`, lactation.AnimalID, formatTime(lactation.CalvedAt), nil, nil, lactation.Status, lactation.Version, formatTime(lactation.CreatedAt), formatTime(lactation.UpdatedAt))
	if err != nil {
		return domain.Lactation{}, mapError("sqlite.Lactation.Create", err)
	}
	lactation.ID, err = result.LastInsertId()
	return lactation, mapError("sqlite.Lactation.Create.lastID", err)
}

func (r lactationRepository) ByID(ctx context.Context, id int64) (domain.Lactation, error) {
	return scanLactation(r.q.QueryRowContext(ctx, lactationSelect+` WHERE id=?`, id))
}
func (r lactationRepository) ActiveByAnimal(ctx context.Context, animalID int64) (domain.Lactation, error) {
	return scanLactation(r.q.QueryRowContext(ctx, lactationSelect+` WHERE animal_id=? AND status IN ('open','dry')`, animalID))
}

const lactationSelect = `SELECT id,animal_id,calved_at,dried_at,closed_at,status,version,created_at,updated_at FROM lactations`

func (r lactationRepository) Update(ctx context.Context, item domain.Lactation, expected int64) error {
	var dried, closed any
	if item.DriedAt != nil {
		dried = formatTime(*item.DriedAt)
	}
	if item.ClosedAt != nil {
		closed = formatTime(*item.ClosedAt)
	}
	result, err := r.q.ExecContext(ctx, `UPDATE lactations SET dried_at=?,closed_at=?,status=?,version=?,updated_at=? WHERE id=? AND version=?`, dried, closed, item.Status, item.Version, formatTime(item.UpdatedAt), item.ID, expected)
	if err != nil {
		return mapError("sqlite.Lactation.Update", err)
	}
	return rowsAffected("sqlite.Lactation.Update", result)
}

func scanLactation(row rowScanner) (domain.Lactation, error) {
	var item domain.Lactation
	var calved, created, updated string
	var dried, closed sql.NullString
	if err := row.Scan(&item.ID, &item.AnimalID, &calved, &dried, &closed, &item.Status, &item.Version, &created, &updated); err != nil {
		return domain.Lactation{}, mapError("sqlite.scanLactation", err)
	}
	var err error
	if item.CalvedAt, err = parseTime(calved); err != nil {
		return domain.Lactation{}, err
	}
	if item.DriedAt, err = nullableTime(dried); err != nil {
		return domain.Lactation{}, err
	}
	if item.ClosedAt, err = nullableTime(closed); err != nil {
		return domain.Lactation{}, err
	}
	if item.CreatedAt, err = parseTime(created); err != nil {
		return domain.Lactation{}, err
	}
	if item.UpdatedAt, err = parseTime(updated); err != nil {
		return domain.Lactation{}, err
	}
	return item, nil
}
