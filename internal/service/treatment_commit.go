package service

import (
	"context"
	"strings"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/ports"
)

type treatmentCommitResult struct {
	treatment domain.Treatment
	err       error
}

func (s *HealthService) completeTreatmentDetached(ctx context.Context, p domain.Principal, id int64, outcome string) (domain.Treatment, error) {
	result := make(chan treatmentCommitResult, 1)
	detached := context.WithoutCancel(ctx)
	go func() {
		updated, err := s.completeTreatmentTransaction(detached, p, id, outcome)
		result <- treatmentCommitResult{treatment: updated, err: err}
	}()

	select {
	case <-ctx.Done():
		return domain.Treatment{}, ctx.Err()
	case completed := <-result:
		return completed.treatment, completed.err
	}
}

func (s *HealthService) completeTreatmentTransaction(ctx context.Context, p domain.Principal, id int64, outcome string) (domain.Treatment, error) {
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
