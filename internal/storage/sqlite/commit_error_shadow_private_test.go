package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/ports"
)

func TestCommitFailurePreservesCauseAfterCleanup(t *testing.T) {
	ctx := context.Background()
	databasePath := filepath.Join(t.TempDir(), "commit-error.db")
	store, err := Open(ctx, databasePath, 2*time.Second)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	now := time.Date(2026, 8, 27, 11, 0, 0, 0, time.UTC)

	commitErr := store.WithinTx(ctx, func(tx ports.Tx) error {
		internal, ok := tx.(repositories)
		if !ok {
			t.Fatalf("transaction repositories type=%T", tx)
		}
		if _, err := internal.q.ExecContext(ctx, `PRAGMA defer_foreign_keys=ON`); err != nil {
			return err
		}
		animal, err := domain.NewAnimal("ORPHAN-015", "Orphan", 9999, now.AddDate(-2, 0, 0), now)
		if err != nil {
			return err
		}
		_, err = tx.Animals().Create(ctx, animal)
		return err
	})
	message := ""
	if commitErr != nil {
		message = strings.ToLower(commitErr.Error())
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close store after failed commit: %v", err)
	}
	store, err = Open(ctx, databasePath, 2*time.Second)
	if err != nil {
		t.Fatalf("reopen store after failed commit: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	var orphanRows int
	if err := store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM animals WHERE tag='ORPHAN-015'`).Scan(&orphanRows); err != nil {
		t.Fatalf("count rolled-back animals: %v", err)
	}
	if commitErr == nil || errors.Is(commitErr, sql.ErrTxDone) || !strings.Contains(message, "commit transaction") || !strings.Contains(message, "foreign key") || orphanRows != 0 {
		t.Fatalf("commit cause lost after cleanup: error=%v tx_done=%v orphan_rows=%d", commitErr, errors.Is(commitErr, sql.ErrTxDone), orphanRows)
	}

	herd, err := domain.NewHerd("Commit Control", 3, now)
	if err != nil {
		t.Fatalf("create control herd value: %v", err)
	}
	if err := store.WithinTx(ctx, func(tx ports.Tx) error {
		_, createErr := tx.Herds().Create(ctx, herd)
		return createErr
	}); err != nil {
		t.Fatalf("normal transaction failed: %v", err)
	}
	var herdRows int
	if err := store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM herds WHERE name='Commit Control'`).Scan(&herdRows); err != nil {
		t.Fatalf("count control herds: %v", err)
	}
	if herdRows != 1 {
		t.Fatalf("normal transaction persisted %d herds, want 1", herdRows)
	}
}
