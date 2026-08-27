package domain

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
)

type AuditEvent struct {
	ID         int64           `json:"id"`
	ActorID    int64           `json:"actor_id"`
	Action     string          `json:"action"`
	ObjectType string          `json:"object_type"`
	ObjectID   string          `json:"object_id"`
	Result     string          `json:"result"`
	RequestID  string          `json:"request_id"`
	Details    json.RawMessage `json:"details"`
	CreatedAt  time.Time       `json:"created_at"`
}

type IdempotencyRecord struct {
	ID          int64           `json:"id"`
	Scope       string          `json:"scope"`
	ActorID     int64           `json:"actor_id"`
	Key         string          `json:"key"`
	RequestHash string          `json:"request_hash"`
	StatusCode  int             `json:"status_code"`
	Response    json.RawMessage `json:"response"`
	ExpiresAt   time.Time       `json:"expires_at"`
	CreatedAt   time.Time       `json:"created_at"`
}

func (r IdempotencyRecord) Matches(scope string, actorID int64, requestHash string, now time.Time) error {
	if !now.Before(r.ExpiresAt) {
		return apperr.Wrap(apperr.ErrExpired, "domain.IdempotencyRecord.Matches", "idempotency record expired", nil)
	}
	if r.Scope != scope || r.ActorID != actorID || r.RequestHash != requestHash {
		return apperr.Wrap(apperr.ErrIdempotency, "domain.IdempotencyRecord.Matches", "key was already used for a different request", nil)
	}
	return nil
}

type JobStatus string

const (
	JobPending   JobStatus = "pending"
	JobRunning   JobStatus = "running"
	JobSucceeded JobStatus = "succeeded"
	JobDead      JobStatus = "dead"
)

type OutboxJob struct {
	ID          int64           `json:"id"`
	Kind        string          `json:"kind"`
	AggregateID string          `json:"aggregate_id"`
	Payload     json.RawMessage `json:"payload"`
	Status      JobStatus       `json:"status"`
	Attempts    int             `json:"attempts"`
	AvailableAt time.Time       `json:"available_at"`
	LeaseOwner  string          `json:"lease_owner,omitempty"`
	LeaseUntil  *time.Time      `json:"lease_until,omitempty"`
	LastError   string          `json:"last_error,omitempty"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
}

type DeliveryResult struct {
	job         OutboxJob
	owner       string
	cause       error
	maxAttempts int
	finishedAt  time.Time
}

func NewDeliveryResult(job OutboxJob, owner string, cause error, maxAttempts int, finishedAt time.Time) DeliveryResult {
	return DeliveryResult{job: job, owner: owner, cause: cause, maxAttempts: maxAttempts, finishedAt: finishedAt}
}

func (r DeliveryResult) Finalize() (OutboxJob, error) {
	job := r.job
	if r.cause == nil {
		return job, job.Succeed(r.owner, r.finishedAt)
	}
	return job, job.Fail(r.owner, r.cause, r.maxAttempts, r.finishedAt)
}

func (j *OutboxJob) Claim(owner string, until, now time.Time) error {
	if j.Status != JobPending && !(j.Status == JobRunning && j.LeaseUntil != nil && !j.LeaseUntil.After(now)) {
		return apperr.Wrap(apperr.ErrConflict, "domain.OutboxJob.Claim", "job is not claimable", nil)
	}
	if owner == "" || !until.After(now) {
		return apperr.Invalid("domain.OutboxJob.Claim", "valid lease owner and deadline are required")
	}
	j.Status = JobRunning
	j.LeaseOwner = owner
	j.LeaseUntil = pointerTime(until.UTC())
	j.UpdatedAt = now.UTC()
	return nil
}

func (j *OutboxJob) Succeed(owner string, now time.Time) error {
	if j.Status != JobRunning || j.LeaseOwner != owner {
		return apperr.Wrap(apperr.ErrConflict, "domain.OutboxJob.Succeed", "worker does not own the job", nil)
	}
	j.Status = JobSucceeded
	j.LeaseOwner = ""
	j.LeaseUntil = nil
	j.LastError = ""
	j.UpdatedAt = now.UTC()
	return nil
}

func (j *OutboxJob) Fail(owner string, cause error, maxAttempts int, now time.Time) error {
	if j.Status != JobRunning || j.LeaseOwner != owner {
		return apperr.Wrap(apperr.ErrConflict, "domain.OutboxJob.Fail", "worker does not own the job", nil)
	}
	if cause == nil || maxAttempts < 1 {
		return apperr.Invalid("domain.OutboxJob.Fail", "cause and maximum attempts are required")
	}
	j.Attempts++
	j.LastError = cause.Error()
	j.LeaseOwner = ""
	j.LeaseUntil = nil
	if j.Attempts >= maxAttempts {
		j.Status = JobDead
	} else {
		j.Status = JobPending
		j.AvailableAt = now.Add(backoff(j.Attempts))
	}
	j.UpdatedAt = now.UTC()
	return nil
}

func backoff(attempt int) time.Duration {
	if attempt < 1 {
		return time.Second
	}
	if attempt > 10 {
		attempt = 10
	}
	return time.Duration(1<<uint(attempt-1)) * time.Second
}

func pointerTime(value time.Time) *time.Time {
	return &value
}

func (j OutboxJob) String() string {
	return fmt.Sprintf("job[%d] %s/%s %s", j.ID, j.Kind, j.AggregateID, j.Status)
}
