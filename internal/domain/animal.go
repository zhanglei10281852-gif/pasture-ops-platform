package domain

import (
	"fmt"
	"strings"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
)

type Herd struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Capacity  int       `json:"capacity"`
	Occupancy int       `json:"occupancy"`
	Version   int64     `json:"version"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func NewHerd(name string, capacity int, now time.Time) (Herd, error) {
	name = strings.TrimSpace(name)
	if len(name) < 2 || len(name) > 80 {
		return Herd{}, apperr.Invalid("domain.NewHerd", "name must contain 2 to 80 characters")
	}
	if capacity < 1 || capacity > 5000 {
		return Herd{}, apperr.Invalid("domain.NewHerd", "capacity must be between 1 and 5000")
	}
	return Herd{Name: name, Capacity: capacity, Version: 1, CreatedAt: now.UTC(), UpdatedAt: now.UTC()}, nil
}

func (h Herd) HasCapacity() bool {
	return h.Occupancy < h.Capacity
}

type AnimalStatus string

const (
	AnimalActive   AnimalStatus = "active"
	AnimalIsolated AnimalStatus = "isolated"
	AnimalDry      AnimalStatus = "dry"
	AnimalSold     AnimalStatus = "sold"
)

type Animal struct {
	ID        int64        `json:"id"`
	Tag       string       `json:"tag"`
	Name      string       `json:"name"`
	HerdID    int64        `json:"herd_id"`
	BirthDate time.Time    `json:"birth_date"`
	Status    AnimalStatus `json:"status"`
	Version   int64        `json:"version"`
	CreatedAt time.Time    `json:"created_at"`
	UpdatedAt time.Time    `json:"updated_at"`
}

type HerdTransfer struct {
	Animal        Animal
	SourceHerdID  int64
	SourceVersion int64
	TargetHerdID  int64
}

func PrepareHerdTransfer(animal Animal, source, target Herd, now time.Time) (HerdTransfer, error) {
	if animal.Status == AnimalSold {
		return HerdTransfer{}, apperr.Wrap(apperr.ErrIllegalState, "domain.PrepareHerdTransfer", "sold animal cannot move", nil)
	}
	if animal.HerdID != source.ID || source.ID == target.ID {
		return HerdTransfer{}, apperr.Invalid("domain.PrepareHerdTransfer", "herd ownership does not permit transfer")
	}
	animal.HerdID = target.ID
	animal.Version++
	animal.UpdatedAt = now.UTC()
	return HerdTransfer{Animal: animal, SourceHerdID: source.ID, SourceVersion: source.Version, TargetHerdID: target.ID}, nil
}

func NewAnimal(tag, name string, herdID int64, birthDate, now time.Time) (Animal, error) {
	tag = strings.ToUpper(strings.TrimSpace(tag))
	name = strings.TrimSpace(name)
	if len(tag) < 3 || len(tag) > 32 {
		return Animal{}, apperr.Invalid("domain.NewAnimal", "tag must contain 3 to 32 characters")
	}
	if herdID <= 0 {
		return Animal{}, apperr.Invalid("domain.NewAnimal", "herd is required")
	}
	if birthDate.IsZero() || birthDate.After(now) {
		return Animal{}, apperr.Invalid("domain.NewAnimal", "birth date must not be in the future")
	}
	if now.Sub(birthDate) > 30*365*24*time.Hour {
		return Animal{}, apperr.Invalid("domain.NewAnimal", "birth date is outside supported range")
	}
	return Animal{Tag: tag, Name: name, HerdID: herdID, BirthDate: birthDate.UTC(), Status: AnimalActive, Version: 1, CreatedAt: now.UTC(), UpdatedAt: now.UTC()}, nil
}

func (a *Animal) Transition(next AnimalStatus, now time.Time) error {
	allowed := map[AnimalStatus]map[AnimalStatus]bool{
		AnimalActive:   {AnimalIsolated: true, AnimalDry: true, AnimalSold: true},
		AnimalIsolated: {AnimalActive: true, AnimalDry: true},
		AnimalDry:      {AnimalActive: true, AnimalIsolated: true, AnimalSold: true},
		AnimalSold:     {},
	}
	if !allowed[a.Status][next] {
		return apperr.Wrap(apperr.ErrIllegalState, "domain.Animal.Transition", fmt.Sprintf("cannot transition animal from %s to %s", a.Status, next), nil)
	}
	a.Status = next
	a.Version++
	a.UpdatedAt = now.UTC()
	return nil
}

func (a Animal) EligibleForMilking() bool {
	return a.Status == AnimalActive
}
