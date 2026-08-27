package service

import (
	"context"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/ports"
)

type MilkingService struct {
	dependencies Dependencies
	eligibility  *milkingEligibilityCache
}

func NewMilking(dependencies Dependencies) *MilkingService {
	return &MilkingService{dependencies: dependencies, eligibility: newMilkingEligibilityCache()}
}

type RecordMilkCommand struct {
	BatchID     int64   `json:"batch_id"`
	AnimalID    int64   `json:"animal_id"`
	Liters      float64 `json:"liters"`
	Temperature float64 `json:"temperature"`
}

func (s *MilkingService) Plan(ctx context.Context, p domain.Principal, herdID int64, shift string) (domain.MilkingBatch, error) {
	if err := p.Require(domain.RoleManager); err != nil {
		return domain.MilkingBatch{}, err
	}
	animals, err := s.eligibleAnimals(ctx, herdID)
	if err != nil {
		return domain.MilkingBatch{}, err
	}
	batch, err := domain.NewMilkingBatch(herdID, shift, len(animals), p.UserID, s.dependencies.Clock.Now())
	if err != nil {
		return domain.MilkingBatch{}, err
	}
	var created domain.MilkingBatch
	err = s.dependencies.Tx.WithinTx(ctx, func(tx ports.Tx) error {
		var inner error
		created, inner = tx.Milking().CreateBatch(ctx, batch)
		if inner != nil {
			return inner
		}
		return appendAudit(ctx, tx.Audits(), p.UserID, "milking.planned", "milking_batch", created.ID, map[string]any{"eligible_animals": len(animals)}, created.CreatedAt)
	})
	return created, err
}

func (s *MilkingService) Start(ctx context.Context, p domain.Principal, id int64) (domain.MilkingBatch, error) {
	if err := p.Require(domain.RoleManager); err != nil {
		return domain.MilkingBatch{}, err
	}
	now := s.dependencies.Clock.Now()
	var updated domain.MilkingBatch
	err := s.dependencies.Tx.WithinTx(ctx, func(tx ports.Tx) error {
		batch, err := tx.Milking().BatchByID(ctx, id)
		if err != nil {
			return err
		}
		expected := batch.Version
		if err := batch.Start(now); err != nil {
			return err
		}
		if err := tx.Milking().UpdateBatch(ctx, batch, expected); err != nil {
			return err
		}
		if err := appendAudit(ctx, tx.Audits(), p.UserID, "milking.started", "milking_batch", batch.ID, map[string]any{"shift": batch.ShiftKey}, now); err != nil {
			return err
		}
		updated = batch
		return nil
	})
	return updated, err
}

func (s *MilkingService) Record(ctx context.Context, p domain.Principal, command RecordMilkCommand) (domain.MilkRecord, error) {
	if err := p.Require(domain.RoleManager); err != nil {
		return domain.MilkRecord{}, err
	}
	if command.Temperature < 30 || command.Temperature > 45 {
		return domain.MilkRecord{}, apperr.Invalid("service.Milking.Record", "temperature is outside supported range")
	}
	now := s.dependencies.Clock.Now()
	var record domain.MilkRecord
	err := s.dependencies.Tx.WithinTx(ctx, func(tx ports.Tx) error {
		batch, err := tx.Milking().BatchByID(ctx, command.BatchID)
		if err != nil {
			return err
		}
		animal, err := tx.Animals().ByID(ctx, command.AnimalID)
		if err != nil {
			return err
		}
		if animal.HerdID != batch.HerdID || !animal.EligibleForMilking() {
			return apperr.Wrap(apperr.ErrConflict, "service.Milking.Record", "animal is not eligible for this batch", nil)
		}
		if _, err := tx.Lactations().ActiveByAnimal(ctx, animal.ID); err != nil {
			return apperr.Wrap(apperr.ErrConflict, "service.Milking.Record", "animal has no active lactation", err)
		}
		expected := batch.Version
		if err := batch.Register(command.Liters, now); err != nil {
			return err
		}
		record = domain.MilkRecord{BatchID: batch.ID, AnimalID: animal.ID, Liters: command.Liters, Temperature: command.Temperature, RecordedBy: p.UserID, RecordedAt: now}
		record, err = tx.Milking().CreateRecord(ctx, record)
		if err != nil {
			return err
		}
		if err := tx.Milking().UpdateBatch(ctx, batch, expected); err != nil {
			return err
		}
		return appendAudit(ctx, tx.Audits(), p.UserID, "milk.recorded", "milk_record", record.ID, map[string]any{"batch_id": batch.ID, "animal_id": animal.ID, "liters": record.Liters}, now)
	})
	return record, err
}

func (s *MilkingService) Complete(ctx context.Context, p domain.Principal, id int64) (domain.MilkingBatch, error) {
	if err := p.Require(domain.RoleManager); err != nil {
		return domain.MilkingBatch{}, err
	}
	now := s.dependencies.Clock.Now()
	var updated domain.MilkingBatch
	err := s.dependencies.Tx.WithinTx(ctx, func(tx ports.Tx) error {
		batch, err := tx.Milking().BatchByID(ctx, id)
		if err != nil {
			return err
		}
		count, err := tx.Milking().RecordCount(ctx, id)
		if err != nil {
			return err
		}
		if count != batch.RecordedAnimals {
			return apperr.Wrap(apperr.ErrConflict, "service.Milking.Complete", "stored record count does not match batch", nil)
		}
		expected := batch.Version
		if err := batch.Complete(now); err != nil {
			return err
		}
		if err := tx.Milking().UpdateBatch(ctx, batch, expected); err != nil {
			return err
		}
		if err := enqueue(ctx, tx.Jobs(), "milking-completed", batch.ID, map[string]any{"liters": batch.TotalLiters, "records": count}, now); err != nil {
			return err
		}
		if err := appendAudit(ctx, tx.Audits(), p.UserID, "milking.completed", "milking_batch", batch.ID, map[string]any{"liters": batch.TotalLiters, "records": count}, now); err != nil {
			return err
		}
		updated = batch
		return nil
	})
	return updated, err
}

func (s *MilkingService) Batch(ctx context.Context, p domain.Principal, id int64) (domain.MilkingBatch, []domain.MilkRecord, error) {
	if p.UserID <= 0 {
		return domain.MilkingBatch{}, nil, apperr.Wrap(apperr.ErrUnauthorized, "service.Milking.Batch", "authentication required", nil)
	}
	batch, err := s.dependencies.Repos.Milking().BatchByID(ctx, id)
	if err != nil {
		return domain.MilkingBatch{}, nil, err
	}
	records, err := s.dependencies.Repos.Milking().Records(ctx, id)
	return batch, records, err
}
