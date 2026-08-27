package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/clock"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/ports"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/requestmeta"
)

type Dependencies struct {
	Tx    ports.Transactor
	Repos ports.Tx
	Clock clock.Clock
}

func appendAudit(ctx context.Context, repo ports.AuditRepository, actorID int64, action, objectType string, objectID int64, details any, now time.Time) error {
	payload, err := json.Marshal(details)
	if err != nil {
		return err
	}
	_, err = repo.Append(ctx, domain.AuditEvent{ActorID: actorID, Action: action, ObjectType: objectType, ObjectID: strconv.FormatInt(objectID, 10), Result: "success", RequestID: requestmeta.RequestID(ctx), Details: payload, CreatedAt: now})
	return err
}

func requestHash(value any) (string, error) {
	payload, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(payload)
	return hex.EncodeToString(digest[:]), nil
}

func saveIdempotentResponse(ctx context.Context, repo ports.IdempotencyRepository, scope string, actorID int64, key, hash string, response any, now time.Time) error {
	payload, err := json.Marshal(response)
	if err != nil {
		return err
	}
	_, err = repo.Save(ctx, domain.IdempotencyRecord{
		Scope:       scope,
		ActorID:     actorID,
		Key:         key,
		RequestHash: hash,
		StatusCode:  201,
		Response:    payload,
		ExpiresAt:   now.Add(24 * time.Hour),
		CreatedAt:   now,
	})
	return err
}

func enqueue(ctx context.Context, repo ports.JobRepository, kind string, aggregateID int64, payload any, now time.Time) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = repo.Enqueue(ctx, domain.OutboxJob{Kind: kind, AggregateID: strconv.FormatInt(aggregateID, 10), Payload: data, Status: domain.JobPending, AvailableAt: now, CreatedAt: now, UpdatedAt: now})
	return err
}
