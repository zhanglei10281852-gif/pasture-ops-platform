package service

import (
	"context"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/ports"
)

type saleState struct {
	animal domain.Animal
	herdID int64
	at     time.Time
}

func (s *HerdService) commitSaleState(ctx context.Context, animalID, version int64) (saleState, error) {
	now := s.dependencies.Clock.Now()
	var state saleState
	err := s.dependencies.Tx.WithinTx(ctx, func(tx ports.Tx) error {
		animal, err := tx.Animals().ByID(ctx, animalID)
		if err != nil {
			return err
		}
		if animal.Version != version {
			return apperr.Wrap(apperr.ErrVersionConflict, "service.Herd.commitSaleState", "animal version changed", nil)
		}
		openCases, err := tx.Health().OpenCountForAnimal(ctx, animalID)
		if err != nil {
			return err
		}
		if openCases != 0 {
			return apperr.Wrap(apperr.ErrConflict, "service.Herd.commitSaleState", "animal has an open health case", nil)
		}
		if _, err := tx.Isolation().OccupiedByAnimal(ctx, animalID); err == nil {
			return apperr.Wrap(apperr.ErrConflict, "service.Herd.commitSaleState", "animal still occupies an isolation slot", nil)
		} else if !apperr.IsKind(err, apperr.ErrNotFound) {
			return err
		}
		if _, err := tx.Lactations().ActiveByAnimal(ctx, animalID); err == nil {
			return apperr.Wrap(apperr.ErrConflict, "service.Herd.commitSaleState", "active lactation must be closed", nil)
		} else if !apperr.IsKind(err, apperr.ErrNotFound) {
			return err
		}
		herd, err := tx.Herds().ByID(ctx, animal.HerdID)
		if err != nil {
			return err
		}
		expected := animal.Version
		if err := animal.Transition(domain.AnimalSold, now); err != nil {
			return err
		}
		if err := tx.Animals().Update(ctx, animal, expected); err != nil {
			return err
		}
		if err := tx.Herds().Release(ctx, herd.ID, herd.Version, now); err != nil {
			return err
		}
		state = saleState{animal: animal, herdID: herd.ID, at: now}
		return nil
	})
	return state, err
}

func (s *HerdService) commitSaleEvidence(ctx context.Context, actorID int64, sale saleState) error {
	return s.dependencies.Tx.WithinTx(ctx, func(tx ports.Tx) error {
		if err := enqueue(ctx, tx.Jobs(), "animal-sold", sale.animal.ID, map[string]any{"tag": sale.animal.Tag, "herd_id": sale.herdID}, sale.at); err != nil {
			return err
		}
		return appendAudit(ctx, tx.Audits(), actorID, "animal.sold", "animal", sale.animal.ID, map[string]any{"tag": sale.animal.Tag, "herd_id": sale.herdID}, sale.at)
	})
}
