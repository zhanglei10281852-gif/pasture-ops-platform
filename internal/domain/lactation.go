package domain

import (
	"fmt"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
)

type LactationStatus string

const (
	LactationOpen   LactationStatus = "open"
	LactationDry    LactationStatus = "dry"
	LactationClosed LactationStatus = "closed"
)

type Lactation struct {
	ID        int64           `json:"id"`
	AnimalID  int64           `json:"animal_id"`
	CalvedAt  time.Time       `json:"calved_at"`
	DriedAt   *time.Time      `json:"dried_at,omitempty"`
	ClosedAt  *time.Time      `json:"closed_at,omitempty"`
	Status    LactationStatus `json:"status"`
	Version   int64           `json:"version"`
	CreatedAt time.Time       `json:"created_at"`
	UpdatedAt time.Time       `json:"updated_at"`
}

func NewLactation(animalID int64, calvedAt, now time.Time) (Lactation, error) {
	if animalID <= 0 {
		return Lactation{}, apperr.Invalid("domain.NewLactation", "animal is required")
	}
	if calvedAt.IsZero() || calvedAt.After(now) {
		return Lactation{}, apperr.Invalid("domain.NewLactation", "calving date is invalid")
	}
	return Lactation{AnimalID: animalID, CalvedAt: calvedAt.UTC(), Status: LactationOpen, Version: 1, CreatedAt: now.UTC(), UpdatedAt: now.UTC()}, nil
}

func (l *Lactation) Dry(now time.Time) error {
	if l.Status != LactationOpen {
		return apperr.Wrap(apperr.ErrIllegalState, "domain.Lactation.Dry", fmt.Sprintf("cannot dry %s lactation", l.Status), nil)
	}
	value := now.UTC()
	l.DriedAt = &value
	l.Status = LactationDry
	l.Version++
	l.UpdatedAt = value
	return nil
}

func (l *Lactation) Close(now time.Time) error {
	if l.Status != LactationDry {
		return apperr.Wrap(apperr.ErrIllegalState, "domain.Lactation.Close", "lactation must be dry before closing", nil)
	}
	value := now.UTC()
	l.ClosedAt = &value
	l.Status = LactationClosed
	l.Version++
	l.UpdatedAt = value
	return nil
}

func (l Lactation) Active() bool {
	return l.Status == LactationOpen
}
