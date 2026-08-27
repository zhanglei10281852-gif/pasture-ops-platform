package sqlite

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestFailedMigrationLedgerWriteRollsBackDDLForRestart(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "migration-restart.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.ExecContext(ctx, `PRAGMA foreign_keys=ON; PRAGMA busy_timeout=2000;`); err != nil {
		t.Fatalf("configure database: %v", err)
	}
	if err := migrate(ctx, db); err != nil {
		t.Fatalf("apply initial migrations: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		DROP TABLE outbox_jobs;
		DROP TABLE audit_events;
		DROP TABLE idempotency_keys;
		DELETE FROM schema_migrations WHERE version='005';
		CREATE TRIGGER reject_005_ledger
		BEFORE INSERT ON schema_migrations
		WHEN NEW.version='005'
		BEGIN SELECT RAISE(ABORT, 'ledger unavailable'); END;
	`); err != nil {
		t.Fatalf("prepare migration failure: %v", err)
	}

	firstErr := migrate(ctx, db)
	if firstErr == nil || !strings.Contains(firstErr.Error(), "ledger unavailable") {
		t.Fatalf("first migration error = %v, want ledger failure", firstErr)
	}
	var tableAfterFailure int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='idempotency_keys'`).Scan(&tableAfterFailure); err != nil {
		t.Fatalf("inspect schema after failed migration: %v", err)
	}
	var ledgerAfterFailure int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version='005'`).Scan(&ledgerAfterFailure); err != nil {
		t.Fatalf("inspect ledger after failed migration: %v", err)
	}
	if _, err := db.ExecContext(ctx, `DROP TRIGGER reject_005_ledger`); err != nil {
		t.Fatalf("remove transient ledger failure: %v", err)
	}

	retryErr := migrate(ctx, db)
	var ledgerAfterRetry int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version='005'`).Scan(&ledgerAfterRetry); err != nil {
		t.Fatalf("inspect ledger after restart: %v", err)
	}
	var finalTables int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('idempotency_keys','audit_events','outbox_jobs')`).Scan(&finalTables); err != nil {
		t.Fatalf("inspect schema after restart: %v", err)
	}
	if tableAfterFailure != 0 || ledgerAfterFailure != 0 || retryErr != nil || ledgerAfterRetry != 1 || finalTables != 3 {
		t.Fatalf("migration recovery = table_after_failure:%d ledger_after_failure:%d retry_error:%v ledger_after_retry:%d final_tables:%d; want atomic rollback then successful restart", tableAfterFailure, ledgerAfterFailure, retryErr, ledgerAfterRetry, finalTables)
	}
}
