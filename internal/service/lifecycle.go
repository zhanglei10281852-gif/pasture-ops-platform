package service

import (
	"context"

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
	sale, err := s.commitSaleState(ctx, animalID, version)
	if err != nil {
		return domain.Animal{}, err
	}
	if err := s.commitSaleEvidence(ctx, principal.UserID, sale); err != nil {
		return domain.Animal{}, err
	}
	return sale.animal, nil
}
