package service

import (
	"context"
	"fmt"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
)

type BatchRegisterItem struct {
	Command        RegisterAnimalCommand `json:"command"`
	IdempotencyKey string                `json:"idempotency_key"`
}

type BatchRegisterResult struct {
	Index  int            `json:"index"`
	Animal *domain.Animal `json:"animal,omitempty"`
	Error  string         `json:"error,omitempty"`
}

type BatchRegisterSummary struct {
	Results   []BatchRegisterResult `json:"results"`
	Succeeded int                   `json:"succeeded"`
	Failed    int                   `json:"failed"`
}

func (s *HerdService) BatchRegister(ctx context.Context, principal domain.Principal, items []BatchRegisterItem) (BatchRegisterSummary, error) {
	if err := principal.Require(domain.RoleManager); err != nil {
		return BatchRegisterSummary{}, err
	}
	if len(items) == 0 || len(items) > 100 {
		return BatchRegisterSummary{}, fmt.Errorf("batch size must be between 1 and 100")
	}
	result := BatchRegisterSummary{Results: make([]BatchRegisterResult, 0, len(items))}
	for index, item := range items {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		animal, err := s.RegisterAnimal(ctx, principal, item.Command, item.IdempotencyKey)
		entry := BatchRegisterResult{Index: index}
		if err != nil {
			entry.Error = err.Error()
			result.Failed++
		} else {
			copy := animal
			entry.Animal = &copy
			result.Succeeded++
		}
		result.Results = append(result.Results, entry)
	}
	return result, nil
}
