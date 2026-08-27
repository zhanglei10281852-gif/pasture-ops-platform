package domain

import (
	"fmt"
	"strings"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
)

type HealthStatus string

const (
	HealthOpen     HealthStatus = "open"
	HealthTriaged  HealthStatus = "triaged"
	HealthTreating HealthStatus = "treating"
	HealthResolved HealthStatus = "resolved"
)

type HealthSeverity string

const (
	SeverityLow      HealthSeverity = "low"
	SeverityModerate HealthSeverity = "moderate"
	SeverityHigh     HealthSeverity = "high"
	SeverityCritical HealthSeverity = "critical"
)

type HealthCase struct {
	ID          int64          `json:"id"`
	AnimalID    int64          `json:"animal_id"`
	Summary     string         `json:"summary"`
	Severity    HealthSeverity `json:"severity"`
	Status      HealthStatus   `json:"status"`
	AssignedVet *int64         `json:"assigned_vet,omitempty"`
	Version     int64          `json:"version"`
	OpenedBy    int64          `json:"opened_by"`
	ResolvedAt  *time.Time     `json:"resolved_at,omitempty"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
}

type Treatment struct {
	ID           int64      `json:"id"`
	HealthCaseID int64      `json:"health_case_id"`
	Instruction  string     `json:"instruction"`
	ScheduledAt  time.Time  `json:"scheduled_at"`
	CompletedAt  *time.Time `json:"completed_at,omitempty"`
	CompletedBy  *int64     `json:"completed_by,omitempty"`
	Outcome      string     `json:"outcome,omitempty"`
	Version      int64      `json:"version"`
	CreatedAt    time.Time  `json:"created_at"`
}

type IsolationSlot struct {
	ID         int64      `json:"id"`
	Code       string     `json:"code"`
	AnimalID   *int64     `json:"animal_id,omitempty"`
	AssignedAt *time.Time `json:"assigned_at,omitempty"`
	ReleasedAt *time.Time `json:"released_at,omitempty"`
	Version    int64      `json:"version"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

type ResolutionSnapshot struct {
	incompleteTreatments int
	checkedAt            time.Time
}

func NewResolutionSnapshot(incompleteTreatments int, checkedAt time.Time) (ResolutionSnapshot, error) {
	if incompleteTreatments < 0 || checkedAt.IsZero() {
		return ResolutionSnapshot{}, apperr.Invalid("domain.NewResolutionSnapshot", "valid treatment count and check time are required")
	}
	return ResolutionSnapshot{incompleteTreatments: incompleteTreatments, checkedAt: checkedAt.UTC()}, nil
}

func (s ResolutionSnapshot) Apply(item HealthCase) (HealthCase, error) {
	err := item.Resolve(s.incompleteTreatments, s.checkedAt)
	return item, err
}

func NewHealthCase(animalID int64, summary string, severity HealthSeverity, actorID int64, now time.Time) (HealthCase, error) {
	summary = strings.TrimSpace(summary)
	if animalID <= 0 || actorID <= 0 {
		return HealthCase{}, apperr.Invalid("domain.NewHealthCase", "animal and reporter are required")
	}
	if len(summary) < 5 || len(summary) > 500 {
		return HealthCase{}, apperr.Invalid("domain.NewHealthCase", "summary must contain 5 to 500 characters")
	}
	switch severity {
	case SeverityLow, SeverityModerate, SeverityHigh, SeverityCritical:
	default:
		return HealthCase{}, apperr.Invalid("domain.NewHealthCase", "severity is invalid")
	}
	return HealthCase{AnimalID: animalID, Summary: summary, Severity: severity, Status: HealthOpen, Version: 1, OpenedBy: actorID, CreatedAt: now.UTC(), UpdatedAt: now.UTC()}, nil
}

func (c *HealthCase) Triage(vetID int64, severity HealthSeverity, now time.Time) error {
	if c.Status != HealthOpen {
		return apperr.Wrap(apperr.ErrIllegalState, "domain.HealthCase.Triage", "case is not open", nil)
	}
	if vetID <= 0 {
		return apperr.Invalid("domain.HealthCase.Triage", "veterinarian is required")
	}
	switch severity {
	case SeverityLow, SeverityModerate, SeverityHigh, SeverityCritical:
	default:
		return apperr.Invalid("domain.HealthCase.Triage", "severity is invalid")
	}
	c.AssignedVet = &vetID
	c.Severity = severity
	c.Status = HealthTriaged
	c.Version++
	c.UpdatedAt = now.UTC()
	return nil
}

func (c *HealthCase) BeginTreatment(now time.Time) error {
	if c.Status != HealthTriaged {
		return apperr.Wrap(apperr.ErrIllegalState, "domain.HealthCase.BeginTreatment", fmt.Sprintf("case is %s", c.Status), nil)
	}
	c.Status = HealthTreating
	c.Version++
	c.UpdatedAt = now.UTC()
	return nil
}

func (c *HealthCase) Resolve(incomplete int, now time.Time) error {
	if c.Status != HealthTreating && c.Status != HealthTriaged {
		return apperr.Wrap(apperr.ErrIllegalState, "domain.HealthCase.Resolve", "case is not under veterinary care", nil)
	}
	if incomplete != 0 {
		return apperr.Wrap(apperr.ErrConflict, "domain.HealthCase.Resolve", "treatments are still incomplete", nil)
	}
	value := now.UTC()
	c.Status = HealthResolved
	c.ResolvedAt = &value
	c.Version++
	c.UpdatedAt = value
	return nil
}

func NewTreatment(caseID int64, instruction string, scheduledAt, now time.Time) (Treatment, error) {
	instruction = strings.TrimSpace(instruction)
	if caseID <= 0 {
		return Treatment{}, apperr.Invalid("domain.NewTreatment", "health case is required")
	}
	if len(instruction) < 5 || len(instruction) > 1000 {
		return Treatment{}, apperr.Invalid("domain.NewTreatment", "instruction must contain 5 to 1000 characters")
	}
	if scheduledAt.Before(now.Add(-time.Minute)) {
		return Treatment{}, apperr.Invalid("domain.NewTreatment", "scheduled time is in the past")
	}
	return Treatment{HealthCaseID: caseID, Instruction: instruction, ScheduledAt: scheduledAt.UTC(), Version: 1, CreatedAt: now.UTC()}, nil
}

func (t *Treatment) Complete(vetID int64, outcome string, now time.Time) error {
	if t.CompletedAt != nil {
		return apperr.Wrap(apperr.ErrConflict, "domain.Treatment.Complete", "treatment already completed", nil)
	}
	if vetID <= 0 || strings.TrimSpace(outcome) == "" {
		return apperr.Invalid("domain.Treatment.Complete", "veterinarian and outcome are required")
	}
	value := now.UTC()
	t.CompletedAt = &value
	t.CompletedBy = &vetID
	t.Outcome = strings.TrimSpace(outcome)
	t.Version++
	return nil
}
