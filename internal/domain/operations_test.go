package domain

import (
	"errors"
	"testing"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
)

func TestIdempotencyRecordMatchesCompleteRequestIdentity(t *testing.T) {
	t.Parallel()
	now := domainTime()
	record := IdempotencyRecord{Scope: "animals.register", ActorID: 8, RequestHash: "abc", ExpiresAt: now.Add(time.Hour)}
	if err := record.Matches("animals.register", 8, "abc", now); err != nil {
		t.Fatalf("matching record rejected: %v", err)
	}
	cases := []struct {
		scope string
		actor int64
		hash  string
	}{
		{scope: "animals.transfer", actor: 8, hash: "abc"},
		{scope: "animals.register", actor: 9, hash: "abc"},
		{scope: "animals.register", actor: 8, hash: "different"},
	}
	for _, test := range cases {
		if err := record.Matches(test.scope, test.actor, test.hash, now); !errors.Is(err, apperr.ErrIdempotency) {
			t.Fatalf("Matches(%+v) error = %v, want idempotency conflict", test, err)
		}
	}
	if err := record.Matches("animals.register", 8, "abc", record.ExpiresAt); !errors.Is(err, apperr.ErrExpired) {
		t.Fatalf("expired match error = %v, want expired", err)
	}
}

func TestOutboxJobLifecycleUsesOwnershipAndBackoff(t *testing.T) {
	t.Parallel()
	now := domainTime()
	job := OutboxJob{ID: 5, Status: JobPending, AvailableAt: now, CreatedAt: now, UpdatedAt: now}
	if err := job.Claim("worker-a", now.Add(30*time.Second), now); err != nil {
		t.Fatalf("claim pending job: %v", err)
	}
	if job.Status != JobRunning || job.LeaseOwner != "worker-a" || job.LeaseUntil == nil {
		t.Fatalf("claim state missing: %+v", job)
	}
	if err := job.Succeed("worker-b", now); !errors.Is(err, apperr.ErrConflict) {
		t.Fatalf("foreign owner success error = %v, want conflict", err)
	}
	firstFailure := errors.New("temporary transport failure")
	if err := job.Fail("worker-a", firstFailure, 3, now); err != nil {
		t.Fatalf("record first failure: %v", err)
	}
	if job.Status != JobPending || job.Attempts != 1 || !job.AvailableAt.Equal(now.Add(time.Second)) {
		t.Fatalf("first retry state = %+v", job)
	}
	if err := job.Claim("worker-b", now.Add(31*time.Second), now.Add(time.Second)); err != nil {
		t.Fatalf("claim retry job: %v", err)
	}
	if err := job.Fail("worker-b", errors.New("second failure"), 3, now.Add(time.Second)); err != nil {
		t.Fatalf("record second failure: %v", err)
	}
	if job.Status != JobPending || job.Attempts != 2 || !job.AvailableAt.Equal(now.Add(3*time.Second)) {
		t.Fatalf("second retry state = %+v", job)
	}
	if err := job.Claim("worker-c", now.Add(time.Minute), now.Add(3*time.Second)); err != nil {
		t.Fatalf("claim final retry: %v", err)
	}
	if err := job.Fail("worker-c", errors.New("permanent failure"), 3, now.Add(4*time.Second)); err != nil {
		t.Fatalf("record terminal failure: %v", err)
	}
	if job.Status != JobDead || job.Attempts != 3 || job.LeaseOwner != "" || job.LeaseUntil != nil {
		t.Fatalf("terminal state = %+v", job)
	}
}

func TestOutboxJobSuccessClearsLease(t *testing.T) {
	t.Parallel()
	now := domainTime()
	job := OutboxJob{Status: JobPending}
	if err := job.Claim("worker-a", now.Add(time.Minute), now); err != nil {
		t.Fatalf("claim job: %v", err)
	}
	if err := job.Succeed("worker-a", now.Add(time.Second)); err != nil {
		t.Fatalf("succeed job: %v", err)
	}
	if job.Status != JobSucceeded || job.LeaseOwner != "" || job.LeaseUntil != nil || job.LastError != "" {
		t.Fatalf("success state = %+v", job)
	}
	if err := job.Claim("worker-b", now.Add(time.Minute), now); !errors.Is(err, apperr.ErrConflict) {
		t.Fatalf("claim succeeded job error = %v, want conflict", err)
	}
}

func TestOutboxJobAllowsExpiredLeaseRecovery(t *testing.T) {
	t.Parallel()
	now := domainTime()
	expired := now.Add(-time.Second)
	job := OutboxJob{Status: JobRunning, LeaseOwner: "stopped-worker", LeaseUntil: &expired}
	if err := job.Claim("recovery-worker", now.Add(time.Minute), now); err != nil {
		t.Fatalf("claim expired lease: %v", err)
	}
	if job.LeaseOwner != "recovery-worker" || job.LeaseUntil == nil || !job.LeaseUntil.Equal(now.Add(time.Minute)) {
		t.Fatalf("recovered lease = %+v", job)
	}
	active := now.Add(time.Minute)
	job = OutboxJob{Status: JobRunning, LeaseOwner: "active-worker", LeaseUntil: &active}
	if err := job.Claim("other-worker", now.Add(2*time.Minute), now); !errors.Is(err, apperr.ErrConflict) {
		t.Fatalf("claim active lease error = %v, want conflict", err)
	}
}

func TestOutboxJobRejectsInvalidLeaseAndFailureInputs(t *testing.T) {
	t.Parallel()
	now := domainTime()
	for _, test := range []struct {
		owner string
		until time.Time
	}{
		{owner: "", until: now.Add(time.Minute)},
		{owner: "worker", until: now},
		{owner: "worker", until: now.Add(-time.Second)},
	} {
		job := OutboxJob{Status: JobPending}
		if err := job.Claim(test.owner, test.until, now); !errors.Is(err, apperr.ErrInvalid) {
			t.Fatalf("Claim(%+v) error = %v, want invalid", test, err)
		}
	}
	job := OutboxJob{Status: JobRunning, LeaseOwner: "worker"}
	if err := job.Fail("worker", nil, 3, now); !errors.Is(err, apperr.ErrInvalid) {
		t.Fatalf("nil cause error = %v, want invalid", err)
	}
	if err := job.Fail("worker", errors.New("failure"), 0, now); !errors.Is(err, apperr.ErrInvalid) {
		t.Fatalf("zero max attempts error = %v, want invalid", err)
	}
}

func TestBackoffCapsAtOperationalMaximum(t *testing.T) {
	t.Parallel()
	wants := map[int]time.Duration{
		-1: time.Second,
		0:  time.Second,
		1:  time.Second,
		2:  2 * time.Second,
		3:  4 * time.Second,
		10: 512 * time.Second,
		11: 512 * time.Second,
		99: 512 * time.Second,
	}
	for attempt, want := range wants {
		if got := backoff(attempt); got != want {
			t.Fatalf("backoff(%d) = %s, want %s", attempt, got, want)
		}
	}
}
