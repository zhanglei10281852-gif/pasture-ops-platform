package domain

import (
	"strings"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
)

type Role string

const (
	RoleManager      Role = "manager"
	RoleVeterinarian Role = "veterinarian"
)

func ParseRole(value string) (Role, error) {
	role := Role(strings.ToLower(strings.TrimSpace(value)))
	switch role {
	case RoleManager, RoleVeterinarian:
		return role, nil
	default:
		return "", apperr.Invalid("domain.ParseRole", "unknown role")
	}
}

type User struct {
	ID           int64     `json:"id"`
	Username     string    `json:"username"`
	PasswordHash string    `json:"-"`
	Role         Role      `json:"role"`
	Active       bool      `json:"active"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func (u User) CanManageProduction() bool {
	return u.Active && u.Role == RoleManager
}

func (u User) CanTreatAnimals() bool {
	return u.Active && u.Role == RoleVeterinarian
}

type Session struct {
	ID        int64      `json:"id"`
	UserID    int64      `json:"user_id"`
	TokenHash string     `json:"-"`
	ExpiresAt time.Time  `json:"expires_at"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

func (s Session) ValidAt(now time.Time) error {
	if s.RevokedAt != nil {
		return apperr.Wrap(apperr.ErrUnauthorized, "domain.Session.ValidAt", "session was revoked", nil)
	}
	if !now.Before(s.ExpiresAt) {
		return apperr.Wrap(apperr.ErrExpired, "domain.Session.ValidAt", "session expired", nil)
	}
	return nil
}

type Principal struct {
	UserID    int64  `json:"user_id"`
	Username  string `json:"username"`
	Role      Role   `json:"role"`
	SessionID int64  `json:"session_id"`
}

func (p Principal) Require(role Role) error {
	if p.Role != role {
		return apperr.Wrap(apperr.ErrForbidden, "domain.Principal.Require", "role is not permitted", nil)
	}
	return nil
}
