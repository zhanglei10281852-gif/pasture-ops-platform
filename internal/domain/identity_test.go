package domain

import (
	"errors"
	"testing"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
)

func TestParseRoleAcceptsBusinessRoles(t *testing.T) {
	t.Parallel()
	cases := []struct {
		input string
		want  Role
	}{
		{input: "manager", want: RoleManager},
		{input: " MANAGER ", want: RoleManager},
		{input: "veterinarian", want: RoleVeterinarian},
		{input: "Veterinarian", want: RoleVeterinarian},
	}
	for _, test := range cases {
		test := test
		t.Run(test.input, func(t *testing.T) {
			t.Parallel()
			got, err := ParseRole(test.input)
			if err != nil {
				t.Fatalf("ParseRole returned error: %v", err)
			}
			if got != test.want {
				t.Fatalf("ParseRole(%q) = %q, want %q", test.input, got, test.want)
			}
		})
	}
}

func TestParseRoleRejectsUnknownRole(t *testing.T) {
	t.Parallel()
	for _, input := range []string{"", "admin", "viewer", "manager,veterinarian"} {
		_, err := ParseRole(input)
		if !errors.Is(err, apperr.ErrInvalid) {
			t.Fatalf("ParseRole(%q) error = %v, want ErrInvalid", input, err)
		}
	}
}

func TestUserCapabilitiesReflectRoleAndActivation(t *testing.T) {
	t.Parallel()
	manager := User{Role: RoleManager, Active: true}
	if !manager.CanManageProduction() {
		t.Fatal("active manager should manage production")
	}
	if manager.CanTreatAnimals() {
		t.Fatal("manager should not perform veterinary treatment")
	}
	vet := User{Role: RoleVeterinarian, Active: true}
	if !vet.CanTreatAnimals() {
		t.Fatal("active veterinarian should treat animals")
	}
	if vet.CanManageProduction() {
		t.Fatal("veterinarian should not manage production")
	}
	manager.Active = false
	vet.Active = false
	if manager.CanManageProduction() || vet.CanTreatAnimals() {
		t.Fatal("inactive users must have no business capability")
	}
}

func TestSessionValidityCoversRevocationAndExpiry(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 27, 8, 0, 0, 0, time.UTC)
	session := Session{ExpiresAt: now.Add(time.Hour)}
	if err := session.ValidAt(now); err != nil {
		t.Fatalf("fresh session should be valid: %v", err)
	}
	if err := session.ValidAt(session.ExpiresAt.Add(-time.Nanosecond)); err != nil {
		t.Fatalf("session should remain valid just before expiry: %v", err)
	}
	if err := session.ValidAt(session.ExpiresAt); !errors.Is(err, apperr.ErrExpired) {
		t.Fatalf("session at expiry error = %v, want ErrExpired", err)
	}
	revoked := now.Add(time.Minute)
	session.RevokedAt = &revoked
	if err := session.ValidAt(now); !errors.Is(err, apperr.ErrUnauthorized) {
		t.Fatalf("revoked session error = %v, want ErrUnauthorized", err)
	}
}

func TestPrincipalRequiresExactBusinessRole(t *testing.T) {
	t.Parallel()
	manager := Principal{UserID: 1, Role: RoleManager}
	if err := manager.Require(RoleManager); err != nil {
		t.Fatalf("manager rejected from manager operation: %v", err)
	}
	if err := manager.Require(RoleVeterinarian); !errors.Is(err, apperr.ErrForbidden) {
		t.Fatalf("manager veterinary check error = %v, want forbidden", err)
	}
	vet := Principal{UserID: 2, Role: RoleVeterinarian}
	if err := vet.Require(RoleVeterinarian); err != nil {
		t.Fatalf("veterinarian rejected from veterinary operation: %v", err)
	}
	if err := vet.Require(RoleManager); !errors.Is(err, apperr.ErrForbidden) {
		t.Fatalf("veterinarian manager check error = %v, want forbidden", err)
	}
}
