package service

import (
	"context"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/ports"
)

type QueryService struct{ dependencies Dependencies }

func NewQueries(dependencies Dependencies) *QueryService {
	return &QueryService{dependencies: dependencies}
}

func (s *QueryService) Herds(ctx context.Context, principal domain.Principal, page ports.Page) ([]domain.Herd, int, error) {
	if principal.UserID <= 0 {
		return nil, 0, apperr.Wrap(apperr.ErrUnauthorized, "service.Query.Herds", "authentication required", nil)
	}
	return s.dependencies.Repos.Herds().List(ctx, page)
}

func (s *QueryService) IsolationSlots(ctx context.Context, principal domain.Principal, page ports.Page) ([]domain.IsolationSlot, int, error) {
	if principal.UserID <= 0 {
		return nil, 0, apperr.Wrap(apperr.ErrUnauthorized, "service.Query.IsolationSlots", "authentication required", nil)
	}
	return s.dependencies.Repos.Isolation().List(ctx, page)
}

func (s *QueryService) Audits(ctx context.Context, principal domain.Principal, filter ports.AuditFilter) ([]domain.AuditEvent, int, error) {
	if err := principal.Require(domain.RoleManager); err != nil {
		return nil, 0, err
	}
	total, err := s.dependencies.Repos.Audits().Count(ctx, filter)
	if err != nil {
		return nil, 0, err
	}
	items, err := s.dependencies.Repos.Audits().Page(ctx, filter)
	if err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

func (s *QueryService) HealthCase(ctx context.Context, principal domain.Principal, id int64) (domain.HealthCase, error) {
	if principal.UserID <= 0 {
		return domain.HealthCase{}, apperr.Wrap(apperr.ErrUnauthorized, "service.Query.HealthCase", "authentication required", nil)
	}
	return s.dependencies.Repos.Health().CaseByID(ctx, id)
}

func (s *QueryService) Users(ctx context.Context, principal domain.Principal, page ports.Page) ([]domain.User, int, error) {
	if err := principal.Require(domain.RoleManager); err != nil {
		return nil, 0, err
	}
	users, total, err := s.dependencies.Repos.Users().List(ctx, page)
	if err != nil {
		return nil, 0, err
	}
	for index := range users {
		users[index].PasswordHash = ""
	}
	return users, total, nil
}

func (s *QueryService) User(ctx context.Context, principal domain.Principal, id int64) (domain.User, error) {
	if err := principal.Require(domain.RoleManager); err != nil {
		return domain.User{}, err
	}
	user, err := s.dependencies.Repos.Users().ByID(ctx, id)
	if err != nil {
		return domain.User{}, err
	}
	user.PasswordHash = ""
	return user, nil
}
