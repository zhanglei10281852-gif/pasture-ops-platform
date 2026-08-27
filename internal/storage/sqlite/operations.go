package sqlite

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/ports"
)

type idempotencyRepository struct{ q querier }

func (r idempotencyRepository) Find(ctx context.Context, scope string, actorID int64, key string) (domain.IdempotencyRecord, error) {
	var item domain.IdempotencyRecord
	var expires, created string
	err := r.q.QueryRowContext(ctx, `SELECT id,scope,actor_id,key,request_hash,status_code,response,expires_at,created_at FROM idempotency_keys WHERE scope=? AND actor_id=? AND key=?`, scope, actorID, key).Scan(&item.ID, &item.Scope, &item.ActorID, &item.Key, &item.RequestHash, &item.StatusCode, &item.Response, &expires, &created)
	if err != nil {
		return domain.IdempotencyRecord{}, mapError("sqlite.Idempotency.Find", err)
	}
	if item.ExpiresAt, err = parseTime(expires); err != nil {
		return domain.IdempotencyRecord{}, err
	}
	if item.CreatedAt, err = parseTime(created); err != nil {
		return domain.IdempotencyRecord{}, err
	}
	item.Response = append([]byte(nil), item.Response...)
	return item, nil
}
func (r idempotencyRepository) Save(ctx context.Context, item domain.IdempotencyRecord) (domain.IdempotencyRecord, error) {
	result, err := r.q.ExecContext(ctx, `INSERT INTO idempotency_keys(scope,actor_id,key,request_hash,status_code,response,expires_at,created_at) VALUES(?,?,?,?,?,?,?,?)`, item.Scope, item.ActorID, item.Key, item.RequestHash, item.StatusCode, []byte(item.Response), formatTime(item.ExpiresAt), formatTime(item.CreatedAt))
	if err != nil {
		return domain.IdempotencyRecord{}, mapError("sqlite.Idempotency.Save", err)
	}
	item.ID, err = result.LastInsertId()
	item.Response = append([]byte(nil), item.Response...)
	return item, mapError("sqlite.Idempotency.Save.lastID", err)
}
func (r idempotencyRepository) DeleteExpired(ctx context.Context, now time.Time) (int64, error) {
	result, err := r.q.ExecContext(ctx, `DELETE FROM idempotency_keys WHERE expires_at<=?`, formatTime(now))
	if err != nil {
		return 0, mapError("sqlite.Idempotency.DeleteExpired", err)
	}
	count, err := result.RowsAffected()
	return count, mapError("sqlite.Idempotency.DeleteExpired.count", err)
}

type auditRepository struct{ q querier }

func (r auditRepository) Append(ctx context.Context, item domain.AuditEvent) (domain.AuditEvent, error) {
	details := item.Details
	if len(details) == 0 {
		details = []byte(`{}`)
	}
	result, err := r.q.ExecContext(ctx, `INSERT INTO audit_events(actor_id,action,object_type,object_id,result,request_id,details,created_at) VALUES(?,?,?,?,?,?,?,?)`, item.ActorID, item.Action, item.ObjectType, item.ObjectID, item.Result, item.RequestID, []byte(details), formatTime(item.CreatedAt))
	if err != nil {
		return domain.AuditEvent{}, mapError("sqlite.Audit.Append", err)
	}
	item.ID, err = result.LastInsertId()
	item.Details = append([]byte(nil), details...)
	return item, mapError("sqlite.Audit.Append.lastID", err)
}
func auditFilter(filter ports.AuditFilter) (string, []any) {
	clauses := []string{"1=1"}
	args := []any{}
	if filter.ActorID > 0 {
		clauses = append(clauses, "actor_id=?")
		args = append(args, filter.ActorID)
	}
	if filter.Action != "" {
		clauses = append(clauses, "action=?")
		args = append(args, filter.Action)
	}
	if filter.ObjectType != "" {
		clauses = append(clauses, "object_type=?")
		args = append(args, filter.ObjectType)
	}
	if filter.ObjectID != "" {
		clauses = append(clauses, "object_id=?")
		args = append(args, filter.ObjectID)
	}
	if filter.From != nil {
		clauses = append(clauses, "created_at>=?")
		args = append(args, formatTime(*filter.From))
	}
	if filter.To != nil {
		clauses = append(clauses, "created_at<?")
		args = append(args, formatTime(*filter.To))
	}
	return strings.Join(clauses, " AND "), args
}

func (r auditRepository) Count(ctx context.Context, filter ports.AuditFilter) (int, error) {
	where, args := auditFilter(filter)
	var total int
	if err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_events WHERE `+where, args...).Scan(&total); err != nil {
		return 0, mapError("sqlite.Audit.Count", err)
	}
	return total, nil
}

func (r auditRepository) Page(ctx context.Context, filter ports.AuditFilter) ([]domain.AuditEvent, error) {
	filter.Page = filter.Page.Normalize()
	where, args := auditFilter(filter)
	queryArgs := append(append([]any{}, args...), filter.Page.Limit, filter.Page.Offset)
	rows, err := r.q.QueryContext(ctx, `SELECT id,actor_id,action,object_type,object_id,result,request_id,details,created_at FROM audit_events WHERE `+where+` ORDER BY created_at DESC,id DESC LIMIT ? OFFSET ?`, queryArgs...)
	if err != nil {
		return nil, mapError("sqlite.Audit.Page", err)
	}
	defer rows.Close()
	items := []domain.AuditEvent{}
	for rows.Next() {
		var item domain.AuditEvent
		var created string
		if err := rows.Scan(&item.ID, &item.ActorID, &item.Action, &item.ObjectType, &item.ObjectID, &item.Result, &item.RequestID, &item.Details, &created); err != nil {
			return nil, mapError("sqlite.Audit.Page.scan", err)
		}
		if item.CreatedAt, err = parseTime(created); err != nil {
			return nil, err
		}
		item.Details = append([]byte(nil), item.Details...)
		items = append(items, item)
	}
	return items, mapError("sqlite.Audit.Page.rows", rows.Err())
}

type jobRepository struct{ q querier }

func (r jobRepository) Enqueue(ctx context.Context, item domain.OutboxJob) (domain.OutboxJob, error) {
	if len(item.Payload) == 0 {
		item.Payload = []byte(`{}`)
	}
	result, err := r.q.ExecContext(ctx, `INSERT INTO outbox_jobs(kind,aggregate_id,payload,status,attempts,available_at,lease_owner,lease_until,last_error,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`, item.Kind, item.AggregateID, []byte(item.Payload), item.Status, item.Attempts, formatTime(item.AvailableAt), item.LeaseOwner, nil, item.LastError, formatTime(item.CreatedAt), formatTime(item.UpdatedAt))
	if err != nil {
		return domain.OutboxJob{}, mapError("sqlite.Job.Enqueue", err)
	}
	item.ID, err = result.LastInsertId()
	item.Payload = append([]byte(nil), item.Payload...)
	return item, mapError("sqlite.Job.Enqueue.lastID", err)
}
func (r jobRepository) Claim(ctx context.Context, owner string, leaseUntil, now time.Time) (domain.OutboxJob, error) {
	row := r.q.QueryRowContext(ctx, `UPDATE outbox_jobs SET status='running',lease_owner=?,lease_until=?,updated_at=? WHERE id=(SELECT id FROM outbox_jobs WHERE (status='pending' AND available_at<=?) OR (status='running' AND lease_until<=?) ORDER BY available_at,id LIMIT 1) AND ((status='pending' AND available_at<=?) OR (status='running' AND lease_until<=?)) RETURNING id,kind,aggregate_id,payload,status,attempts,available_at,lease_owner,lease_until,last_error,created_at,updated_at`, owner, formatTime(leaseUntil), formatTime(now), formatTime(now), formatTime(now), formatTime(now), formatTime(now))
	return scanJob(row)
}
func (r jobRepository) Save(ctx context.Context, item domain.OutboxJob) error {
	var lease any
	if item.LeaseUntil != nil {
		lease = formatTime(*item.LeaseUntil)
	}
	result, err := r.q.ExecContext(ctx, `UPDATE outbox_jobs SET status=?,attempts=?,available_at=?,lease_owner=?,lease_until=?,last_error=?,updated_at=? WHERE id=?`, item.Status, item.Attempts, formatTime(item.AvailableAt), item.LeaseOwner, lease, item.LastError, formatTime(item.UpdatedAt), item.ID)
	if err != nil {
		return mapError("sqlite.Job.Save", err)
	}
	return rowsAffected("sqlite.Job.Save", result)
}
func (r jobRepository) RecoverExpired(ctx context.Context, now time.Time) (int64, error) {
	result, err := r.q.ExecContext(ctx, `UPDATE outbox_jobs SET status='pending',lease_owner='',lease_until=NULL,available_at=?,updated_at=? WHERE status='running' AND lease_until<=?`, formatTime(now), formatTime(now), formatTime(now))
	if err != nil {
		return 0, mapError("sqlite.Job.RecoverExpired", err)
	}
	count, err := result.RowsAffected()
	return count, mapError("sqlite.Job.RecoverExpired.count", err)
}
func (r jobRepository) ByID(ctx context.Context, id int64) (domain.OutboxJob, error) {
	return scanJob(r.q.QueryRowContext(ctx, `SELECT id,kind,aggregate_id,payload,status,attempts,available_at,lease_owner,lease_until,last_error,created_at,updated_at FROM outbox_jobs WHERE id=?`, id))
}
func scanJob(row rowScanner) (domain.OutboxJob, error) {
	var item domain.OutboxJob
	var available, created, updated string
	var lease sql.NullString
	if err := row.Scan(&item.ID, &item.Kind, &item.AggregateID, &item.Payload, &item.Status, &item.Attempts, &available, &item.LeaseOwner, &lease, &item.LastError, &created, &updated); err != nil {
		return domain.OutboxJob{}, mapError("sqlite.scanJob", err)
	}
	var err error
	if item.AvailableAt, err = parseTime(available); err != nil {
		return domain.OutboxJob{}, err
	}
	if item.LeaseUntil, err = nullableTime(lease); err != nil {
		return domain.OutboxJob{}, err
	}
	if item.CreatedAt, err = parseTime(created); err != nil {
		return domain.OutboxJob{}, err
	}
	if item.UpdatedAt, err = parseTime(updated); err != nil {
		return domain.OutboxJob{}, err
	}
	item.Payload = append([]byte(nil), item.Payload...)
	return item, nil
}
