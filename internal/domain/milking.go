package domain

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
)

type MilkingStatus string

const (
	MilkingPlanned   MilkingStatus = "planned"
	MilkingRunning   MilkingStatus = "running"
	MilkingCompleted MilkingStatus = "completed"
	MilkingCancelled MilkingStatus = "cancelled"
)

type MilkingBatch struct {
	ID              int64         `json:"id"`
	HerdID          int64         `json:"herd_id"`
	ShiftKey        string        `json:"shift_key"`
	Status          MilkingStatus `json:"status"`
	ExpectedAnimals int           `json:"expected_animals"`
	RecordedAnimals int           `json:"recorded_animals"`
	TotalLiters     float64       `json:"total_liters"`
	Version         int64         `json:"version"`
	StartedAt       *time.Time    `json:"started_at,omitempty"`
	CompletedAt     *time.Time    `json:"completed_at,omitempty"`
	CreatedBy       int64         `json:"created_by"`
	CreatedAt       time.Time     `json:"created_at"`
	UpdatedAt       time.Time     `json:"updated_at"`
}

type MilkRecord struct {
	ID          int64     `json:"id"`
	BatchID     int64     `json:"batch_id"`
	AnimalID    int64     `json:"animal_id"`
	Liters      float64   `json:"liters"`
	Temperature float64   `json:"temperature"`
	RecordedBy  int64     `json:"recorded_by"`
	RecordedAt  time.Time `json:"recorded_at"`
}

type MilkingCompletion struct {
	Batch       MilkingBatch
	RecordCount int
}

func NewMilkingBatch(herdID int64, shift string, expected int, actorID int64, now time.Time) (MilkingBatch, error) {
	shift = strings.TrimSpace(shift)
	if herdID <= 0 || actorID <= 0 {
		return MilkingBatch{}, apperr.Invalid("domain.NewMilkingBatch", "herd and actor are required")
	}
	if len(shift) < 3 || len(shift) > 64 {
		return MilkingBatch{}, apperr.Invalid("domain.NewMilkingBatch", "shift key must contain 3 to 64 characters")
	}
	if expected <= 0 {
		return MilkingBatch{}, apperr.Wrap(apperr.ErrConflict, "domain.NewMilkingBatch", "no eligible animals", nil)
	}
	return MilkingBatch{HerdID: herdID, ShiftKey: shift, Status: MilkingPlanned, ExpectedAnimals: expected, Version: 1, CreatedBy: actorID, CreatedAt: now.UTC(), UpdatedAt: now.UTC()}, nil
}

func (b *MilkingBatch) Start(now time.Time) error {
	if b.Status != MilkingPlanned {
		return apperr.Wrap(apperr.ErrIllegalState, "domain.MilkingBatch.Start", fmt.Sprintf("batch is %s", b.Status), nil)
	}
	value := now.UTC()
	b.Status = MilkingRunning
	b.StartedAt = &value
	b.Version++
	b.UpdatedAt = value
	return nil
}

func (b *MilkingBatch) Register(liters float64, now time.Time) error {
	if b.Status != MilkingRunning {
		return apperr.Wrap(apperr.ErrIllegalState, "domain.MilkingBatch.Register", "batch is not running", nil)
	}
	if liters <= 0 || liters > 100 || math.IsNaN(liters) || math.IsInf(liters, 0) {
		return apperr.Invalid("domain.MilkingBatch.Register", "liters are outside the supported range")
	}
	if b.RecordedAnimals >= b.ExpectedAnimals {
		return apperr.Wrap(apperr.ErrConflict, "domain.MilkingBatch.Register", "all expected animals are already recorded", nil)
	}
	b.RecordedAnimals++
	b.TotalLiters = math.Round((b.TotalLiters+liters)*1000) / 1000
	b.Version++
	b.UpdatedAt = now.UTC()
	return nil
}

func (b *MilkingBatch) Complete(now time.Time) error {
	if b.Status != MilkingRunning {
		return apperr.Wrap(apperr.ErrIllegalState, "domain.MilkingBatch.Complete", "batch is not running", nil)
	}
	if b.RecordedAnimals != b.ExpectedAnimals {
		return apperr.Wrap(apperr.ErrConflict, "domain.MilkingBatch.Complete", "milk records are incomplete", nil)
	}
	value := now.UTC()
	b.Status = MilkingCompleted
	b.CompletedAt = &value
	b.Version++
	b.UpdatedAt = value
	return nil
}

func (b MilkingBatch) PrepareCompletion(recordCount int, now time.Time) (MilkingCompletion, error) {
	if recordCount != b.RecordedAnimals {
		return MilkingCompletion{}, apperr.Wrap(apperr.ErrConflict, "domain.MilkingBatch.PrepareCompletion", "stored record count does not match batch", nil)
	}
	if err := b.Complete(now); err != nil {
		return MilkingCompletion{}, err
	}
	return MilkingCompletion{Batch: b, RecordCount: recordCount}, nil
}

func (b *MilkingBatch) Cancel(now time.Time) error {
	if b.Status != MilkingPlanned {
		return apperr.Wrap(apperr.ErrConflict, "domain.MilkingBatch.Cancel", "only an untouched planned batch can be cancelled", nil)
	}
	b.Status = MilkingCancelled
	b.Version++
	b.UpdatedAt = now.UTC()
	return nil
}
