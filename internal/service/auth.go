package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
)

type AuthService struct {
	dependencies Dependencies
	sessionTTL   time.Duration
	cache        *sessionCache
}

type LoginResult struct {
	Token     string           `json:"token"`
	ExpiresAt time.Time        `json:"expires_at"`
	Principal domain.Principal `json:"principal"`
}

func NewAuth(dependencies Dependencies, sessionTTL time.Duration) *AuthService {
	return &AuthService{dependencies: dependencies, sessionTTL: sessionTTL, cache: newSessionCache()}
}

func (s *AuthService) SeedUser(ctx context.Context, username, password string, role domain.Role) (domain.User, error) {
	username = strings.ToLower(strings.TrimSpace(username))
	if len(username) < 3 || len(username) > 80 || len(password) < 12 {
		return domain.User{}, apperr.Invalid("service.Auth.SeedUser", "username or password does not meet policy")
	}
	if _, err := domain.ParseRole(string(role)); err != nil {
		return domain.User{}, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return domain.User{}, apperr.Wrap(apperr.ErrInvalid, "service.Auth.SeedUser", "password could not be secured", err)
	}
	now := s.dependencies.Clock.Now()
	user := domain.User{Username: username, PasswordHash: string(hash), Role: role, Active: true, CreatedAt: now, UpdatedAt: now}
	created, err := s.dependencies.Repos.Users().Create(ctx, user)
	if apperr.IsKind(err, apperr.ErrConflict) {
		existing, getErr := s.dependencies.Repos.Users().ByUsername(ctx, username)
		if getErr != nil {
			return domain.User{}, getErr
		}
		if existing.Role != role {
			return domain.User{}, apperr.Wrap(apperr.ErrConflict, "service.Auth.SeedUser", "existing user has a different role", nil)
		}
		return existing, nil
	}
	return created, err
}

func (s *AuthService) Login(ctx context.Context, username, password string) (LoginResult, error) {
	user, err := s.dependencies.Repos.Users().ByUsername(ctx, strings.ToLower(strings.TrimSpace(username)))
	if err != nil {
		return LoginResult{}, apperr.Wrap(apperr.ErrUnauthorized, "service.Auth.Login", "credentials are invalid", err)
	}
	if !user.Active || bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)) != nil {
		return LoginResult{}, apperr.Wrap(apperr.ErrUnauthorized, "service.Auth.Login", "credentials are invalid", nil)
	}
	token, err := newToken()
	if err != nil {
		return LoginResult{}, err
	}
	now := s.dependencies.Clock.Now()
	session := domain.Session{UserID: user.ID, TokenHash: hashToken(token), ExpiresAt: now.Add(s.sessionTTL), CreatedAt: now}
	created, err := s.dependencies.Repos.Sessions().Create(ctx, session)
	if err != nil {
		return LoginResult{}, err
	}
	return LoginResult{Token: token, ExpiresAt: created.ExpiresAt, Principal: domain.Principal{UserID: user.ID, Username: user.Username, Role: user.Role, SessionID: created.ID}}, nil
}

func (s *AuthService) Authenticate(ctx context.Context, token string) (domain.Principal, error) {
	if strings.TrimSpace(token) == "" {
		return domain.Principal{}, apperr.Wrap(apperr.ErrUnauthorized, "service.Auth.Authenticate", "token is required", nil)
	}
	session, user, err := s.dependencies.Repos.Sessions().ByTokenHash(ctx, hashToken(token))
	if err != nil {
		return domain.Principal{}, apperr.Wrap(apperr.ErrUnauthorized, "service.Auth.Authenticate", "session is invalid", err)
	}
	if err := session.ValidAt(s.dependencies.Clock.Now()); err != nil {
		return domain.Principal{}, err
	}
	if !user.Active {
		return domain.Principal{}, apperr.Wrap(apperr.ErrUnauthorized, "service.Auth.Authenticate", "user is inactive", nil)
	}
	return domain.Principal{UserID: user.ID, Username: user.Username, Role: user.Role, SessionID: session.ID}, nil
}

func (s *AuthService) AuthenticateCached(ctx context.Context, token string) (domain.Principal, error) {
	token = strings.TrimSpace(token)
	if principal, ok := s.cache.get(token); ok {
		return principal, nil
	}
	principal, err := s.Authenticate(ctx, token)
	if err != nil {
		return domain.Principal{}, err
	}
	s.cache.put(token, principal)
	return principal, nil
}

func (s *AuthService) Logout(ctx context.Context, principal domain.Principal) error {
	return s.dependencies.Repos.Sessions().Revoke(ctx, principal.SessionID, s.dependencies.Clock.Now())
}

func (s *AuthService) Cleanup(ctx context.Context) (int64, error) {
	return s.dependencies.Repos.Sessions().DeleteExpired(ctx, s.dependencies.Clock.Now())
}
func newToken() (string, error) {
	buffer := make([]byte, 32)
	if _, err := rand.Read(buffer); err != nil {
		return "", apperr.Wrap(apperr.ErrInvalid, "service.Auth.newToken", "secure randomness unavailable", err)
	}
	return base64.RawURLEncoding.EncodeToString(buffer), nil
}
func hashToken(token string) string {
	digest := sha256.Sum256([]byte(token))
	return hex.EncodeToString(digest[:])
}
