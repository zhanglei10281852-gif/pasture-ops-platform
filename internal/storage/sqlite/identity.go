package sqlite

import (
	"context"
	"database/sql"
	"time"

	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/domain"
	"github.com/zhanglei10281852-gif/pasture-ops-platform/internal/ports"
)

type userRepository struct{ q querier }

func (r userRepository) Create(ctx context.Context, user domain.User) (domain.User, error) {
	result, err := r.q.ExecContext(ctx, `INSERT INTO users(username,password_hash,role,active,created_at,updated_at) VALUES(?,?,?,?,?,?)`, user.Username, user.PasswordHash, user.Role, user.Active, formatTime(user.CreatedAt), formatTime(user.UpdatedAt))
	if err != nil {
		return domain.User{}, mapError("sqlite.User.Create", err)
	}
	user.ID, err = result.LastInsertId()
	return user, mapError("sqlite.User.Create.lastID", err)
}

func (r userRepository) ByID(ctx context.Context, id int64) (domain.User, error) {
	return scanUser(r.q.QueryRowContext(ctx, `SELECT id,username,password_hash,role,active,created_at,updated_at FROM users WHERE id=?`, id))
}

func (r userRepository) ByUsername(ctx context.Context, username string) (domain.User, error) {
	return scanUser(r.q.QueryRowContext(ctx, `SELECT id,username,password_hash,role,active,created_at,updated_at FROM users WHERE username=?`, username))
}

func (r userRepository) List(ctx context.Context, page ports.Page) ([]domain.User, int, error) {
	page = page.Normalize()
	var total int
	if err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&total); err != nil {
		return nil, 0, mapError("sqlite.User.List.count", err)
	}
	rows, err := r.q.QueryContext(ctx, `SELECT id,username,password_hash,role,active,created_at,updated_at FROM users ORDER BY username LIMIT ? OFFSET ?`, page.Limit, page.Offset)
	if err != nil {
		return nil, 0, mapError("sqlite.User.List", err)
	}
	defer rows.Close()
	users := []domain.User{}
	for rows.Next() {
		user, err := scanUser(rows)
		if err != nil {
			return nil, 0, err
		}
		users = append(users, user)
	}
	return users, total, mapError("sqlite.User.List.rows", rows.Err())
}

type rowScanner interface{ Scan(...any) error }

func scanUser(row rowScanner) (domain.User, error) {
	var user domain.User
	var created, updated string
	if err := row.Scan(&user.ID, &user.Username, &user.PasswordHash, &user.Role, &user.Active, &created, &updated); err != nil {
		return domain.User{}, mapError("sqlite.scanUser", err)
	}
	var err error
	if user.CreatedAt, err = parseTime(created); err != nil {
		return domain.User{}, err
	}
	if user.UpdatedAt, err = parseTime(updated); err != nil {
		return domain.User{}, err
	}
	return user, nil
}

type sessionRepository struct{ q querier }

func (r sessionRepository) Create(ctx context.Context, session domain.Session) (domain.Session, error) {
	result, err := r.q.ExecContext(ctx, `INSERT INTO sessions(user_id,token_hash,expires_at,revoked_at,created_at) VALUES(?,?,?,?,?)`, session.UserID, session.TokenHash, formatTime(session.ExpiresAt), nil, formatTime(session.CreatedAt))
	if err != nil {
		return domain.Session{}, mapError("sqlite.Session.Create", err)
	}
	session.ID, err = result.LastInsertId()
	return session, mapError("sqlite.Session.Create.lastID", err)
}

func (r sessionRepository) ByTokenHash(ctx context.Context, hash string) (domain.Session, domain.User, error) {
	row := r.q.QueryRowContext(ctx, `SELECT s.id,s.user_id,s.token_hash,s.expires_at,s.revoked_at,s.created_at,u.id,u.username,u.password_hash,u.role,u.active,u.created_at,u.updated_at FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.token_hash=?`, hash)
	var session domain.Session
	var user domain.User
	var expires, created, userCreated, userUpdated string
	var revoked sql.NullString
	if err := row.Scan(&session.ID, &session.UserID, &session.TokenHash, &expires, &revoked, &created, &user.ID, &user.Username, &user.PasswordHash, &user.Role, &user.Active, &userCreated, &userUpdated); err != nil {
		return domain.Session{}, domain.User{}, mapError("sqlite.Session.ByTokenHash", err)
	}
	var err error
	if session.ExpiresAt, err = parseTime(expires); err != nil {
		return domain.Session{}, domain.User{}, err
	}
	if session.CreatedAt, err = parseTime(created); err != nil {
		return domain.Session{}, domain.User{}, err
	}
	if session.RevokedAt, err = nullableTime(revoked); err != nil {
		return domain.Session{}, domain.User{}, err
	}
	if user.CreatedAt, err = parseTime(userCreated); err != nil {
		return domain.Session{}, domain.User{}, err
	}
	if user.UpdatedAt, err = parseTime(userUpdated); err != nil {
		return domain.Session{}, domain.User{}, err
	}
	return session, user, nil
}

func (r sessionRepository) Revoke(ctx context.Context, id int64, now time.Time) error {
	result, err := r.q.ExecContext(ctx, `UPDATE sessions SET revoked_at=? WHERE id=? AND revoked_at IS NULL`, formatTime(now), id)
	if err != nil {
		return mapError("sqlite.Session.Revoke", err)
	}
	return rowsAffected("sqlite.Session.Revoke", result)
}

func (r sessionRepository) DeleteExpired(ctx context.Context, now time.Time) (int64, error) {
	result, err := r.q.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at<=? OR revoked_at IS NOT NULL`, formatTime(now))
	if err != nil {
		return 0, mapError("sqlite.Session.DeleteExpired", err)
	}
	count, err := result.RowsAffected()
	return count, mapError("sqlite.Session.DeleteExpired.count", err)
}
