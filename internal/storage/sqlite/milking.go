package sqlite

import (
	"context"
	"database/sql"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
)

type milkingRepository struct{ q querier }

func (r milkingRepository) CreateBatch(ctx context.Context, batch domain.MilkingBatch) (domain.MilkingBatch, error) {
	result, err := r.q.ExecContext(ctx, `INSERT INTO milking_batches(herd_id,shift_key,status,expected_animals,recorded_animals,total_liters,version,started_at,completed_at,created_by,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, batch.HerdID, batch.ShiftKey, batch.Status, batch.ExpectedAnimals, batch.RecordedAnimals, batch.TotalLiters, batch.Version, nil, nil, batch.CreatedBy, formatTime(batch.CreatedAt), formatTime(batch.UpdatedAt))
	if err != nil {
		return domain.MilkingBatch{}, mapError("sqlite.Milking.CreateBatch", err)
	}
	batch.ID, err = result.LastInsertId()
	return batch, mapError("sqlite.Milking.CreateBatch.lastID", err)
}

func (r milkingRepository) BatchByID(ctx context.Context, id int64) (domain.MilkingBatch, error) {
	return scanMilkingBatch(r.q.QueryRowContext(ctx, milkingBatchSelect+` WHERE id=?`, id))
}

const milkingBatchSelect = `SELECT id,herd_id,shift_key,status,expected_animals,recorded_animals,total_liters,version,started_at,completed_at,created_by,created_at,updated_at FROM milking_batches`

func (r milkingRepository) UpdateBatch(ctx context.Context, batch domain.MilkingBatch, expected int64) error {
	var started, completed any
	if batch.StartedAt != nil {
		started = formatTime(*batch.StartedAt)
	}
	if batch.CompletedAt != nil {
		completed = formatTime(*batch.CompletedAt)
	}
	result, err := r.q.ExecContext(ctx, `UPDATE milking_batches SET status=?,expected_animals=?,recorded_animals=?,total_liters=?,version=?,started_at=?,completed_at=?,updated_at=? WHERE id=? AND version=?`, batch.Status, batch.ExpectedAnimals, batch.RecordedAnimals, batch.TotalLiters, batch.Version, started, completed, formatTime(batch.UpdatedAt), batch.ID, expected)
	if err != nil {
		return mapError("sqlite.Milking.UpdateBatch", err)
	}
	return rowsAffected("sqlite.Milking.UpdateBatch", result)
}
func (r milkingRepository) CreateRecord(ctx context.Context, record domain.MilkRecord) (domain.MilkRecord, error) {
	result, err := r.q.ExecContext(ctx, `INSERT INTO milk_records(batch_id,animal_id,liters,temperature,recorded_by,recorded_at) VALUES(?,?,?,?,?,?)`, record.BatchID, record.AnimalID, record.Liters, record.Temperature, record.RecordedBy, formatTime(record.RecordedAt))
	if err != nil {
		return domain.MilkRecord{}, mapError("sqlite.Milking.CreateRecord", err)
	}
	record.ID, err = result.LastInsertId()
	return record, mapError("sqlite.Milking.CreateRecord.lastID", err)
}
func (r milkingRepository) Records(ctx context.Context, batchID int64) ([]domain.MilkRecord, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT id,batch_id,animal_id,liters,temperature,recorded_by,recorded_at FROM milk_records WHERE batch_id=? ORDER BY animal_id`, batchID)
	if err != nil {
		return nil, mapError("sqlite.Milking.Records", err)
	}
	defer rows.Close()
	items := []domain.MilkRecord{}
	for rows.Next() {
		var item domain.MilkRecord
		var recorded string
		if err := rows.Scan(&item.ID, &item.BatchID, &item.AnimalID, &item.Liters, &item.Temperature, &item.RecordedBy, &recorded); err != nil {
			return nil, mapError("sqlite.Milking.Records.scan", err)
		}
		if item.RecordedAt, err = parseTime(recorded); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, mapError("sqlite.Milking.Records.rows", rows.Err())
}
func (r milkingRepository) RecordCount(ctx context.Context, batchID int64) (int, error) {
	var count int
	err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM milk_records WHERE batch_id=?`, batchID).Scan(&count)
	return count, mapError("sqlite.Milking.RecordCount", err)
}
func scanMilkingBatch(row rowScanner) (domain.MilkingBatch, error) {
	var item domain.MilkingBatch
	var started, completed sql.NullString
	var created, updated string
	if err := row.Scan(&item.ID, &item.HerdID, &item.ShiftKey, &item.Status, &item.ExpectedAnimals, &item.RecordedAnimals, &item.TotalLiters, &item.Version, &started, &completed, &item.CreatedBy, &created, &updated); err != nil {
		return domain.MilkingBatch{}, mapError("sqlite.scanMilkingBatch", err)
	}
	var err error
	if item.StartedAt, err = nullableTime(started); err != nil {
		return domain.MilkingBatch{}, err
	}
	if item.CompletedAt, err = nullableTime(completed); err != nil {
		return domain.MilkingBatch{}, err
	}
	if item.CreatedAt, err = parseTime(created); err != nil {
		return domain.MilkingBatch{}, err
	}
	if item.UpdatedAt, err = parseTime(updated); err != nil {
		return domain.MilkingBatch{}, err
	}
	return item, nil
}
