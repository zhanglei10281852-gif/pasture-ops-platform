package service

import (
	"context"
	"strings"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/ports"
)

type HealthService struct{ dependencies Dependencies }

func NewHealth(dependencies Dependencies) *HealthService {
	return &HealthService{dependencies: dependencies}
}

func (s *HealthService) Report(ctx context.Context, p domain.Principal, animalID int64, summary string, severity domain.HealthSeverity) (domain.HealthCase, error) {
	if p.Role != domain.RoleManager && p.Role != domain.RoleVeterinarian {
		return domain.HealthCase{}, apperr.Wrap(apperr.ErrForbidden, "service.Health.Report", "role is not permitted", nil)
	}
	item, err := domain.NewHealthCase(animalID, summary, severity, p.UserID, s.dependencies.Clock.Now())
	if err != nil {
		return domain.HealthCase{}, err
	}
	var created domain.HealthCase
	err = s.dependencies.Tx.WithinTx(ctx, func(tx ports.Tx) error {
		if _, err := tx.Animals().ByID(ctx, animalID); err != nil {
			return err
		}
		var inner error
		created, inner = tx.Health().CreateCase(ctx, item)
		if inner != nil {
			return inner
		}
		if err := appendAudit(ctx, tx.Audits(), p.UserID, "health_case.reported", "health_case", created.ID, map[string]any{"animal_id": animalID, "severity": severity}, created.CreatedAt); err != nil {
			return err
		}
		if severity == domain.SeverityHigh || severity == domain.SeverityCritical {
			return enqueue(ctx, tx.Jobs(), "health-alert", created.ID, map[string]any{"animal_id": animalID, "severity": severity}, created.CreatedAt)
		}
		return nil
	})
	return created, err
}

func (s *HealthService) Triage(ctx context.Context, p domain.Principal, id int64, severity domain.HealthSeverity) (domain.HealthCase, error) {
	if err := p.Require(domain.RoleVeterinarian); err != nil {
		return domain.HealthCase{}, err
	}
	now := s.dependencies.Clock.Now()
	var updated domain.HealthCase
	err := s.dependencies.Tx.WithinTx(ctx, func(tx ports.Tx) error {
		item, err := tx.Health().CaseByID(ctx, id)
		if err != nil {
			return err
		}
		expected := item.Version
		if err := item.Triage(p.UserID, severity, now); err != nil {
			return err
		}
		if err := tx.Health().UpdateCase(ctx, item, expected); err != nil {
			return err
		}
		if err := appendAudit(ctx, tx.Audits(), p.UserID, "health_case.triaged", "health_case", item.ID, map[string]any{"severity": severity}, now); err != nil {
			return err
		}
		updated = item
		return nil
	})
	return updated, err
}

func (s *HealthService) AddTreatment(ctx context.Context, p domain.Principal, caseID int64, instruction string, scheduledAt time.Time) (domain.Treatment, error) {
	if err := p.Require(domain.RoleVeterinarian); err != nil {
		return domain.Treatment{}, err
	}
	now := s.dependencies.Clock.Now()
	treatment, err := domain.NewTreatment(caseID, instruction, scheduledAt, now)
	if err != nil {
		return domain.Treatment{}, err
	}
	var created domain.Treatment
	err = s.dependencies.Tx.WithinTx(ctx, func(tx ports.Tx) error {
		item, err := tx.Health().CaseByID(ctx, caseID)
		if err != nil {
			return err
		}
		if item.AssignedVet == nil || *item.AssignedVet != p.UserID {
			return apperr.Wrap(apperr.ErrForbidden, "service.Health.AddTreatment", "case belongs to another veterinarian", nil)
		}
		if item.Status == domain.HealthTriaged {
			expected := item.Version
			if err := item.BeginTreatment(now); err != nil {
				return err
			}
			if err := tx.Health().UpdateCase(ctx, item, expected); err != nil {
				return err
			}
		}
		created, err = tx.Health().CreateTreatment(ctx, treatment)
		if err != nil {
			return err
		}
		return appendAudit(ctx, tx.Audits(), p.UserID, "treatment.created", "treatment", created.ID, map[string]any{"health_case_id": caseID, "scheduled_at": scheduledAt}, now)
	})
	return created, err
}

func (s *HealthService) CompleteTreatment(ctx context.Context, p domain.Principal, id int64, outcome string) (domain.Treatment, error) {
	if err := p.Require(domain.RoleVeterinarian); err != nil {
		return domain.Treatment{}, err
	}
	now := s.dependencies.Clock.Now()
	var updated domain.Treatment
	err := s.dependencies.Tx.WithinTx(ctx, func(tx ports.Tx) error {
		item, err := tx.Health().TreatmentByID(ctx, id)
		if err != nil {
			return err
		}
		caseItem, err := tx.Health().CaseByID(ctx, item.HealthCaseID)
		if err != nil {
			return err
		}
		if caseItem.AssignedVet == nil || *caseItem.AssignedVet != p.UserID {
			return apperr.Wrap(apperr.ErrForbidden, "service.Health.CompleteTreatment", "case belongs to another veterinarian", nil)
		}
		expected := item.Version
		if err := item.Complete(p.UserID, outcome, now); err != nil {
			return err
		}
		if err := tx.Health().UpdateTreatment(ctx, item, expected); err != nil {
			return err
		}
		if err := enqueue(ctx, tx.Jobs(), "treatment-completed", item.ID, map[string]any{"health_case_id": item.HealthCaseID, "outcome": strings.TrimSpace(outcome)}, now); err != nil {
			return err
		}
		if err := appendAudit(ctx, tx.Audits(), p.UserID, "treatment.completed", "treatment", item.ID, map[string]any{"health_case_id": item.HealthCaseID}, now); err != nil {
			return err
		}
		updated = item
		return nil
	})
	return updated, err
}

func (s *HealthService) Resolve(ctx context.Context, p domain.Principal, id int64) (domain.HealthCase, error) {
	if err := p.Require(domain.RoleVeterinarian); err != nil {
		return domain.HealthCase{}, err
	}
	now := s.dependencies.Clock.Now()
	incomplete, err := s.dependencies.Repos.Health().IncompleteTreatmentCount(ctx, id)
	if err != nil {
		return domain.HealthCase{}, err
	}
	snapshot, err := domain.NewResolutionSnapshot(incomplete, now)
	if err != nil {
		return domain.HealthCase{}, err
	}
	var updated domain.HealthCase
	err = s.dependencies.Tx.WithinTx(ctx, func(tx ports.Tx) error {
		item, err := tx.Health().CaseByID(ctx, id)
		if err != nil {
			return err
		}
		if item.AssignedVet == nil || *item.AssignedVet != p.UserID {
			return apperr.Wrap(apperr.ErrForbidden, "service.Health.Resolve", "case belongs to another veterinarian", nil)
		}
		expected := item.Version
		item, err = snapshot.Apply(item)
		if err != nil {
			return err
		}
		if err := tx.Health().UpdateCase(ctx, item, expected); err != nil {
			return err
		}
		if err := appendAudit(ctx, tx.Audits(), p.UserID, "health_case.resolved", "health_case", item.ID, map[string]any{"animal_id": item.AnimalID}, now); err != nil {
			return err
		}
		updated = item
		return nil
	})
	return updated, err
}

func (s *HealthService) AssignIsolation(ctx context.Context, p domain.Principal, caseID int64) (domain.IsolationSlot, error) {
	if err := p.Require(domain.RoleVeterinarian); err != nil {
		return domain.IsolationSlot{}, err
	}
	now := s.dependencies.Clock.Now()
	var slot domain.IsolationSlot
	err := s.dependencies.Tx.WithinTx(ctx, func(tx ports.Tx) error {
		healthCase, err := tx.Health().CaseByID(ctx, caseID)
		if err != nil {
			return err
		}
		if healthCase.Status == domain.HealthResolved {
			return apperr.Wrap(apperr.ErrIllegalState, "service.Health.AssignIsolation", "resolved case cannot allocate isolation", nil)
		}
		animal, err := tx.Animals().ByID(ctx, healthCase.AnimalID)
		if err != nil {
			return err
		}
		expected := animal.Version
		if err := animal.Transition(domain.AnimalIsolated, now); err != nil {
			return err
		}
		slot, err = tx.Isolation().AssignAvailable(ctx, animal.ID, now)
		if err != nil {
			return apperr.Wrap(apperr.ErrCapacity, "service.Health.AssignIsolation", "no isolation slot is available", err)
		}
		if err := tx.Animals().Update(ctx, animal, expected); err != nil {
			return err
		}
		return appendAudit(ctx, tx.Audits(), p.UserID, "isolation.assigned", "isolation_slot", slot.ID, map[string]any{"animal_id": animal.ID, "health_case_id": caseID}, now)
	})
	return slot, err
}

func (s *HealthService) ReleaseIsolation(ctx context.Context, p domain.Principal, animalID int64) error {
	if err := p.Require(domain.RoleVeterinarian); err != nil {
		return err
	}
	now := s.dependencies.Clock.Now()
	return s.dependencies.Tx.WithinTx(ctx, func(tx ports.Tx) error {
		open, err := tx.Health().OpenCountForAnimal(ctx, animalID)
		if err != nil {
			return err
		}
		if open != 0 {
			return apperr.Wrap(apperr.ErrConflict, "service.Health.ReleaseIsolation", "animal still has an open health case", nil)
		}
		slot, err := tx.Isolation().OccupiedByAnimal(ctx, animalID)
		if err != nil {
			return err
		}
		animal, err := tx.Animals().ByID(ctx, animalID)
		if err != nil {
			return err
		}
		expected := animal.Version
		if err := animal.Transition(domain.AnimalActive, now); err != nil {
			return err
		}
		if err := tx.Isolation().Release(ctx, slot.ID, animalID, now); err != nil {
			return err
		}
		if err := tx.Animals().Update(ctx, animal, expected); err != nil {
			return err
		}
		return appendAudit(ctx, tx.Audits(), p.UserID, "isolation.released", "isolation_slot", slot.ID, map[string]any{"animal_id": animalID}, now)
	})
}
