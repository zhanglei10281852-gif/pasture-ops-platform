package service

import (
	"context"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/ports"
)

func (s *HerdService) CloseLactation(ctx context.Context, principal domain.Principal, id int64) (domain.Lactation, error) {
	if err := principal.Require(domain.RoleManager); err != nil {
		return domain.Lactation{}, err
	}
	now := s.dependencies.Clock.Now()
	var updated domain.Lactation
	err := s.dependencies.Tx.WithinTx(ctx, func(tx ports.Tx) error {
		lactation, err := tx.Lactations().ByID(ctx, id)
		if err != nil {
			return err
		}
		expected := lactation.Version
		if err := lactation.Close(now); err != nil {
			return err
		}
		if err := tx.Lactations().Update(ctx, lactation, expected); err != nil {
			return err
		}
		if err := appendAudit(ctx, tx.Audits(), principal.UserID, "lactation.closed", "lactation", lactation.ID, map[string]any{"animal_id": lactation.AnimalID}, now); err != nil {
			return err
		}
		updated = lactation
		return nil
	})
	return updated, err
}

func (s *HerdService) SellAnimal(ctx context.Context, principal domain.Principal, animalID, version int64) (domain.Animal, error) {
	if err := principal.Require(domain.RoleManager); err != nil {
		return domain.Animal{}, err
	}
	now := s.dependencies.Clock.Now()
	var sold domain.Animal
	err := s.dependencies.Tx.WithinTx(ctx, func(tx ports.Tx) error {
		animal, err := tx.Animals().ByID(ctx, animalID)
		if err != nil {
			return err
		}
		if animal.Version != version {
			return apperr.Wrap(apperr.ErrVersionConflict, "service.Herd.SellAnimal", "animal version changed", nil)
		}
		openCases, err := tx.Health().OpenCountForAnimal(ctx, animalID)
		if err != nil {
			return err
		}
		if openCases != 0 {
			return apperr.Wrap(apperr.ErrConflict, "service.Herd.SellAnimal", "animal has an open health case", nil)
		}
		if _, err := tx.Isolation().OccupiedByAnimal(ctx, animalID); err == nil {
			return apperr.Wrap(apperr.ErrConflict, "service.Herd.SellAnimal", "animal still occupies an isolation slot", nil)
		} else if !apperr.IsKind(err, apperr.ErrNotFound) {
			return err
		}
		if _, err := tx.Lactations().ActiveByAnimal(ctx, animalID); err == nil {
			return apperr.Wrap(apperr.ErrConflict, "service.Herd.SellAnimal", "active lactation must be closed", nil)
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
		if err := enqueue(ctx, tx.Jobs(), "animal-sold", animal.ID, map[string]any{"tag": animal.Tag, "herd_id": herd.ID}, now); err != nil {
			return err
		}
		if err := appendAudit(ctx, tx.Audits(), principal.UserID, "animal.sold", "animal", animal.ID, map[string]any{"tag": animal.Tag, "herd_id": herd.ID}, now); err != nil {
			return err
		}
		sold = animal
		return nil
	})
	return sold, err
}
