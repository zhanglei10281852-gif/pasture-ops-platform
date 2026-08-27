package service

import (
	"context"
	"encoding/json"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/ports"
)

type HerdService struct{ dependencies Dependencies }

func NewHerd(dependencies Dependencies) *HerdService { return &HerdService{dependencies: dependencies} }

type RegisterAnimalCommand struct {
	Tag       string    `json:"tag"`
	Name      string    `json:"name"`
	HerdID    int64     `json:"herd_id"`
	BirthDate time.Time `json:"birth_date"`
}
type TransferAnimalCommand struct {
	AnimalID     int64 `json:"animal_id"`
	TargetHerdID int64 `json:"target_herd_id"`
	Version      int64 `json:"version"`
}

func (s *HerdService) CreateHerd(ctx context.Context, p domain.Principal, name string, capacity int) (domain.Herd, error) {
	if err := p.Require(domain.RoleManager); err != nil {
		return domain.Herd{}, err
	}
	herd, err := domain.NewHerd(name, capacity, s.dependencies.Clock.Now())
	if err != nil {
		return domain.Herd{}, err
	}
	var created domain.Herd
	err = s.dependencies.Tx.WithinTx(ctx, func(tx ports.Tx) error {
		var inner error
		created, inner = tx.Herds().Create(ctx, herd)
		if inner != nil {
			return inner
		}
		return appendAudit(ctx, tx.Audits(), p.UserID, "herd.created", "herd", created.ID, map[string]any{"name": created.Name, "capacity": created.Capacity}, created.CreatedAt)
	})
	return created, err
}

func (s *HerdService) RegisterAnimal(ctx context.Context, p domain.Principal, command RegisterAnimalCommand, idempotencyKey string) (domain.Animal, error) {
	if err := p.Require(domain.RoleManager); err != nil {
		return domain.Animal{}, err
	}
	if idempotencyKey == "" {
		return domain.Animal{}, apperr.Invalid("service.Herd.RegisterAnimal", "idempotency key is required")
	}
	hash, err := requestHash(command)
	if err != nil {
		return domain.Animal{}, err
	}
	now := s.dependencies.Clock.Now()
	if existing, findErr := s.dependencies.Repos.Idempotency().Find(ctx, "animals.register", p.UserID, idempotencyKey); findErr == nil {
		if err := existing.Matches("animals.register", p.UserID, hash, now); err != nil {
			return domain.Animal{}, err
		}
		var replay domain.Animal
		if err := json.Unmarshal(existing.Response, &replay); err != nil {
			return domain.Animal{}, err
		}
		return replay, nil
	} else if !apperr.IsKind(findErr, apperr.ErrNotFound) {
		return domain.Animal{}, findErr
	}
	animal, err := domain.NewAnimal(command.Tag, command.Name, command.HerdID, command.BirthDate, now)
	if err != nil {
		return domain.Animal{}, err
	}
	var created domain.Animal
	err = s.dependencies.Tx.WithinTx(ctx, func(tx ports.Tx) error {
		herd, err := tx.Herds().ByID(ctx, command.HerdID)
		if err != nil {
			return err
		}
		if err := tx.Herds().Reserve(ctx, herd.ID, herd.Version, now); err != nil {
			return err
		}
		created, err = tx.Animals().Create(ctx, animal)
		if err != nil {
			return err
		}
		if err := appendAudit(ctx, tx.Audits(), p.UserID, "animal.registered", "animal", created.ID, map[string]any{"tag": created.Tag, "herd_id": created.HerdID}, now); err != nil {
			return err
		}
		response, err := json.Marshal(created)
		if err != nil {
			return err
		}
		_, err = tx.Idempotency().Save(ctx, domain.IdempotencyRecord{Scope: "animals.register", ActorID: p.UserID, Key: idempotencyKey, RequestHash: hash, StatusCode: 201, Response: response, ExpiresAt: now.Add(24 * time.Hour), CreatedAt: now})
		return err
	})
	return created, err
}

func (s *HerdService) TransferAnimal(ctx context.Context, p domain.Principal, command TransferAnimalCommand) (domain.Animal, error) {
	if err := p.Require(domain.RoleManager); err != nil {
		return domain.Animal{}, err
	}
	now := s.dependencies.Clock.Now()
	var updated domain.Animal
	err := s.dependencies.Tx.WithinTx(ctx, func(tx ports.Tx) error {
		animal, err := tx.Animals().ByID(ctx, command.AnimalID)
		if err != nil {
			return err
		}
		if animal.Version != command.Version {
			return apperr.Wrap(apperr.ErrVersionConflict, "service.Herd.TransferAnimal", "animal version changed", nil)
		}
		if animal.Status == domain.AnimalSold {
			return apperr.Wrap(apperr.ErrIllegalState, "service.Herd.TransferAnimal", "sold animal cannot move", nil)
		}
		if animal.HerdID == command.TargetHerdID {
			return apperr.Invalid("service.Herd.TransferAnimal", "target herd matches current herd")
		}
		source, err := tx.Herds().ByID(ctx, animal.HerdID)
		if err != nil {
			return err
		}
		target, err := tx.Herds().ByID(ctx, command.TargetHerdID)
		if err != nil {
			return err
		}
		if err := tx.Herds().Reserve(ctx, target.ID, target.Version, now); err != nil {
			return err
		}
		if err := tx.Herds().Release(ctx, source.ID, source.Version, now); err != nil {
			return err
		}
		expected := animal.Version
		animal.HerdID = target.ID
		animal.Version++
		animal.UpdatedAt = now
		if err := tx.Animals().Update(ctx, animal, expected); err != nil {
			return err
		}
		if err := appendAudit(ctx, tx.Audits(), p.UserID, "animal.transferred", "animal", animal.ID, map[string]any{"from": source.ID, "to": target.ID}, now); err != nil {
			return err
		}
		updated = animal
		return nil
	})
	return updated, err
}

func (s *HerdService) OpenLactation(ctx context.Context, p domain.Principal, animalID int64, calvedAt time.Time) (domain.Lactation, error) {
	if err := p.Require(domain.RoleManager); err != nil {
		return domain.Lactation{}, err
	}
	now := s.dependencies.Clock.Now()
	lactation, err := domain.NewLactation(animalID, calvedAt, now)
	if err != nil {
		return domain.Lactation{}, err
	}
	var created domain.Lactation
	err = s.dependencies.Tx.WithinTx(ctx, func(tx ports.Tx) error {
		animal, err := tx.Animals().ByID(ctx, animalID)
		if err != nil {
			return err
		}
		if animal.Status == domain.AnimalSold || animal.Status == domain.AnimalDry {
			return apperr.Wrap(apperr.ErrIllegalState, "service.Herd.OpenLactation", "animal is not eligible", nil)
		}
		created, err = tx.Lactations().Create(ctx, lactation)
		if err != nil {
			return err
		}
		return appendAudit(ctx, tx.Audits(), p.UserID, "lactation.opened", "lactation", created.ID, map[string]any{"animal_id": animalID}, now)
	})
	return created, err
}

func (s *HerdService) DryLactation(ctx context.Context, p domain.Principal, id int64) (domain.Lactation, error) {
	if err := p.Require(domain.RoleManager); err != nil {
		return domain.Lactation{}, err
	}
	now := s.dependencies.Clock.Now()
	var updated domain.Lactation
	err := s.dependencies.Tx.WithinTx(ctx, func(tx ports.Tx) error {
		item, err := tx.Lactations().ByID(ctx, id)
		if err != nil {
			return err
		}
		expected := item.Version
		if err := item.Dry(now); err != nil {
			return err
		}
		if err := tx.Lactations().Update(ctx, item, expected); err != nil {
			return err
		}
		animal, err := tx.Animals().ByID(ctx, item.AnimalID)
		if err != nil {
			return err
		}
		animalExpected := animal.Version
		if err := animal.Transition(domain.AnimalDry, now); err != nil {
			return err
		}
		if err := tx.Animals().Update(ctx, animal, animalExpected); err != nil {
			return err
		}
		if err := appendAudit(ctx, tx.Audits(), p.UserID, "lactation.dried", "lactation", item.ID, map[string]any{"animal_id": item.AnimalID}, now); err != nil {
			return err
		}
		updated = item
		return nil
	})
	return updated, err
}

func (s *HerdService) ListAnimals(ctx context.Context, p domain.Principal, filter ports.AnimalFilter) ([]domain.Animal, int, error) {
	if p.UserID <= 0 {
		return nil, 0, apperr.Wrap(apperr.ErrUnauthorized, "service.Herd.ListAnimals", "authentication required", nil)
	}
	return s.dependencies.Repos.Animals().List(ctx, filter)
}
