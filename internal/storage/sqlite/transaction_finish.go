package sqlite

import (
	"database/sql"
	"fmt"
)

func finishTransaction(tx *sql.Tx) (err error) {
	defer func() {
		if err != nil {
			err = tx.Rollback()
		}
	}()
	if commitErr := tx.Commit(); commitErr != nil {
		return fmt.Errorf("commit transaction: %w", commitErr)
	}
	return nil
}
