package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/apperr"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/ports"
	_ "modernc.org/sqlite"
)

type Store struct {
	db *sql.DB
}

type querier interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

type repositories struct {
	q querier
}

func Open(ctx context.Context, path string, busyTimeout time.Duration) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, apperr.Invalid("sqlite.Open", "database path is required")
	}
	dsn := path
	if path != ":memory:" && !strings.HasPrefix(path, "file:") {
		absolute, err := filepath.Abs(path)
		if err != nil {
			return nil, fmt.Errorf("resolve database path: %w", err)
		}
		dsn = "file:" + filepath.ToSlash(absolute)
	}
	separator := "?"
	if strings.Contains(dsn, "?") {
		separator = "&"
	}
	params := url.Values{}
	params.Add("_pragma", "foreign_keys(1)")
	params.Add("_pragma", "journal_mode(WAL)")
	params.Add("_pragma", fmt.Sprintf("busy_timeout(%d)", busyTimeout.Milliseconds()))
	db, err := sql.Open("sqlite", dsn+separator+params.Encode())
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(4)
	db.SetConnMaxIdleTime(5 * time.Minute)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}
	if err := migrate(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

func OpenMemory(ctx context.Context) (*Store, error) {
	return Open(ctx, "file:pasture-memory?mode=memory&cache=shared", time.Second)
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) Ping(ctx context.Context) error {
	if err := s.db.PingContext(ctx); err != nil {
		return fmt.Errorf("ping database: %w", err)
	}
	return nil
}

func (s *Store) WithinTx(ctx context.Context, operation func(ports.Tx) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	repos := repositories{q: tx}
	if err := operation(repos); err != nil {
		if rollbackErr := tx.Rollback(); rollbackErr != nil {
			return errors.Join(err, fmt.Errorf("rollback transaction: %w", rollbackErr))
		}
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

func (s *Store) Repositories() ports.Tx {
	return repositories{q: s.db}
}

func (r repositories) Users() ports.UserRepository              { return userRepository{q: r.q} }
func (r repositories) Sessions() ports.SessionRepository        { return sessionRepository{q: r.q} }
func (r repositories) Herds() ports.HerdRepository              { return herdRepository{q: r.q} }
func (r repositories) Animals() ports.AnimalRepository          { return animalRepository{q: r.q} }
func (r repositories) Lactations() ports.LactationRepository    { return lactationRepository{q: r.q} }
func (r repositories) Feeds() ports.FeedRepository              { return feedRepository{q: r.q} }
func (r repositories) Milking() ports.MilkingRepository         { return milkingRepository{q: r.q} }
func (r repositories) Health() ports.HealthRepository           { return healthRepository{q: r.q} }
func (r repositories) Isolation() ports.IsolationRepository     { return isolationRepository{q: r.q} }
func (r repositories) Jobs() ports.JobRepository                { return jobRepository{q: r.q} }
func (r repositories) Audits() ports.AuditRepository            { return auditRepository{q: r.q} }
func (r repositories) Idempotency() ports.IdempotencyRepository { return idempotencyRepository{q: r.q} }

func mapError(op string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return apperr.Wrap(apperr.ErrNotFound, op, "record was not found", err)
	}
	message := strings.ToLower(err.Error())
	switch {
	case strings.Contains(message, "unique constraint"):
		return apperr.Wrap(apperr.ErrConflict, op, "unique business constraint was violated", err)
	case strings.Contains(message, "foreign key constraint"):
		return apperr.Wrap(apperr.ErrConflict, op, "related record does not exist or is still referenced", err)
	case strings.Contains(message, "check constraint"):
		return apperr.Wrap(apperr.ErrInvalid, op, "database business constraint was violated", err)
	case strings.Contains(message, "database is locked") || strings.Contains(message, "busy"):
		return apperr.Wrap(apperr.ErrConflict, op, "database is busy; retry the operation", err)
	default:
		return fmt.Errorf("%s: %w", op, err)
	}
}

func formatTime(value time.Time) string {
	return value.UTC().Format(time.RFC3339Nano)
}

func parseTime(value string) (time.Time, error) {
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse timestamp %q: %w", value, err)
	}
	return parsed.UTC(), nil
}

func nullableTime(value sql.NullString) (*time.Time, error) {
	if !value.Valid {
		return nil, nil
	}
	parsed, err := parseTime(value.String)
	if err != nil {
		return nil, err
	}
	return &parsed, nil
}

func rowsAffected(op string, result sql.Result) error {
	count, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("%s rows affected: %w", op, err)
	}
	if count == 0 {
		return apperr.Wrap(apperr.ErrVersionConflict, op, "record changed concurrently", nil)
	}
	return nil
}
