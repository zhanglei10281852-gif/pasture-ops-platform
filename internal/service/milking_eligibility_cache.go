package service

import (
	"context"
	"sync"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
)

type milkingEligibilityCache struct {
	mu     sync.RWMutex
	byHerd map[int64][]domain.Animal
}

func newMilkingEligibilityCache() *milkingEligibilityCache {
	return &milkingEligibilityCache{byHerd: make(map[int64][]domain.Animal)}
}

func (s *MilkingService) eligibleAnimals(ctx context.Context, herdID int64) ([]domain.Animal, error) {
	s.eligibility.mu.RLock()
	cached, exists := s.eligibility.byHerd[herdID]
	s.eligibility.mu.RUnlock()
	if exists {
		return append([]domain.Animal(nil), cached...), nil
	}

	animals, err := s.dependencies.Repos.Animals().EligibleForMilking(ctx, herdID)
	if err != nil {
		return nil, err
	}
	s.eligibility.mu.Lock()
	s.eligibility.byHerd[herdID] = append([]domain.Animal(nil), animals...)
	s.eligibility.mu.Unlock()
	return append([]domain.Animal(nil), animals...), nil
}
