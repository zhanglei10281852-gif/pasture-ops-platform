package domain

import (
	"errors"
	"testing"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
)

func domainTime() time.Time {
	return time.Date(2026, 8, 27, 9, 30, 0, 0, time.UTC)
}

func TestNewHerdValidatesNameAndCapacity(t *testing.T) {
	t.Parallel()
	now := domainTime()
	herd, err := NewHerd("North Lactation", 120, now)
	if err != nil {
		t.Fatalf("NewHerd returned error: %v", err)
	}
	if herd.Name != "North Lactation" || herd.Capacity != 120 || herd.Version != 1 {
		t.Fatalf("unexpected herd: %+v", herd)
	}
	if !herd.CreatedAt.Equal(now) || !herd.UpdatedAt.Equal(now) {
		t.Fatalf("herd timestamps are not normalized: %+v", herd)
	}
	invalid := []struct {
		name     string
		capacity int
	}{
		{name: "", capacity: 10},
		{name: "x", capacity: 10},
		{name: "valid", capacity: 0},
		{name: "valid", capacity: -1},
		{name: "valid", capacity: 5001},
	}
	for _, input := range invalid {
		if _, err := NewHerd(input.name, input.capacity, now); !errors.Is(err, apperr.ErrInvalid) {
			t.Fatalf("NewHerd(%q,%d) error = %v, want invalid", input.name, input.capacity, err)
		}
	}
}

func TestHerdCapacityReflectsOccupancy(t *testing.T) {
	t.Parallel()
	herd := Herd{Capacity: 2}
	if !herd.HasCapacity() {
		t.Fatal("empty herd should have capacity")
	}
	herd.Occupancy = 1
	if !herd.HasCapacity() {
		t.Fatal("partially occupied herd should have capacity")
	}
	herd.Occupancy = 2
	if herd.HasCapacity() {
		t.Fatal("full herd should not have capacity")
	}
}

func TestNewAnimalNormalizesTagAndValidatesDates(t *testing.T) {
	t.Parallel()
	now := domainTime()
	animal, err := NewAnimal(" cow-014 ", "Meadow", 4, now.AddDate(-2, 0, 0), now)
	if err != nil {
		t.Fatalf("NewAnimal returned error: %v", err)
	}
	if animal.Tag != "COW-014" || animal.Status != AnimalActive || animal.Version != 1 {
		t.Fatalf("unexpected animal: %+v", animal)
	}
	if !animal.EligibleForMilking() {
		t.Fatal("active animal should be eligible before other constraints")
	}
	cases := []struct {
		tag   string
		herd  int64
		birth time.Time
	}{
		{tag: "x", herd: 1, birth: now.AddDate(-1, 0, 0)},
		{tag: "valid", herd: 0, birth: now.AddDate(-1, 0, 0)},
		{tag: "valid", herd: 1, birth: time.Time{}},
		{tag: "valid", herd: 1, birth: now.Add(time.Second)},
		{tag: "valid", herd: 1, birth: now.AddDate(-31, 0, 0)},
	}
	for _, test := range cases {
		if _, err := NewAnimal(test.tag, "", test.herd, test.birth, now); !errors.Is(err, apperr.ErrInvalid) {
			t.Fatalf("NewAnimal(%q) error = %v, want invalid", test.tag, err)
		}
	}
}

func TestAnimalStateMachineAllowsOnlyBusinessTransitions(t *testing.T) {
	t.Parallel()
	now := domainTime()
	cases := []struct {
		from AnimalStatus
		to   AnimalStatus
	}{
		{from: AnimalActive, to: AnimalIsolated},
		{from: AnimalActive, to: AnimalDry},
		{from: AnimalActive, to: AnimalSold},
		{from: AnimalIsolated, to: AnimalActive},
		{from: AnimalIsolated, to: AnimalDry},
		{from: AnimalDry, to: AnimalActive},
		{from: AnimalDry, to: AnimalIsolated},
		{from: AnimalDry, to: AnimalSold},
	}
	for _, test := range cases {
		animal := Animal{Status: test.from, Version: 8}
		if err := animal.Transition(test.to, now); err != nil {
			t.Fatalf("transition %s -> %s failed: %v", test.from, test.to, err)
		}
		if animal.Status != test.to || animal.Version != 9 || !animal.UpdatedAt.Equal(now) {
			t.Fatalf("transition %s -> %s produced %+v", test.from, test.to, animal)
		}
	}
}

func TestAnimalStateMachineRejectsTerminalAndSelfTransitions(t *testing.T) {
	t.Parallel()
	now := domainTime()
	cases := []struct {
		from AnimalStatus
		to   AnimalStatus
	}{
		{from: AnimalActive, to: AnimalActive},
		{from: AnimalIsolated, to: AnimalSold},
		{from: AnimalSold, to: AnimalActive},
		{from: AnimalSold, to: AnimalDry},
		{from: AnimalSold, to: AnimalIsolated},
	}
	for _, test := range cases {
		animal := Animal{Status: test.from, Version: 5}
		err := animal.Transition(test.to, now)
		if !errors.Is(err, apperr.ErrIllegalState) {
			t.Fatalf("transition %s -> %s error = %v, want illegal state", test.from, test.to, err)
		}
		if animal.Status != test.from || animal.Version != 5 {
			t.Fatalf("failed transition mutated animal: %+v", animal)
		}
	}
}

func TestLactationLifecycleRequiresDryBeforeClose(t *testing.T) {
	t.Parallel()
	now := domainTime()
	lactation, err := NewLactation(7, now.AddDate(0, -2, 0), now)
	if err != nil {
		t.Fatalf("NewLactation returned error: %v", err)
	}
	if !lactation.Active() {
		t.Fatal("new lactation should be active")
	}
	if err := lactation.Close(now); !errors.Is(err, apperr.ErrIllegalState) {
		t.Fatalf("close before dry error = %v, want illegal state", err)
	}
	driedAt := now.Add(time.Hour)
	if err := lactation.Dry(driedAt); err != nil {
		t.Fatalf("dry lactation: %v", err)
	}
	if lactation.Active() || lactation.DriedAt == nil || !lactation.DriedAt.Equal(driedAt) {
		t.Fatalf("dry state not recorded: %+v", lactation)
	}
	closedAt := driedAt.Add(24 * time.Hour)
	if err := lactation.Close(closedAt); err != nil {
		t.Fatalf("close dry lactation: %v", err)
	}
	if lactation.Status != LactationClosed || lactation.ClosedAt == nil || !lactation.ClosedAt.Equal(closedAt) {
		t.Fatalf("close state not recorded: %+v", lactation)
	}
	if err := lactation.Dry(closedAt); !errors.Is(err, apperr.ErrIllegalState) {
		t.Fatalf("dry closed lactation error = %v, want illegal state", err)
	}
}

func TestNewLactationRejectsInvalidIdentityAndDate(t *testing.T) {
	t.Parallel()
	now := domainTime()
	if _, err := NewLactation(0, now, now); !errors.Is(err, apperr.ErrInvalid) {
		t.Fatalf("zero animal error = %v, want invalid", err)
	}
	if _, err := NewLactation(1, time.Time{}, now); !errors.Is(err, apperr.ErrInvalid) {
		t.Fatalf("zero date error = %v, want invalid", err)
	}
	if _, err := NewLactation(1, now.Add(time.Second), now); !errors.Is(err, apperr.ErrInvalid) {
		t.Fatalf("future date error = %v, want invalid", err)
	}
}
