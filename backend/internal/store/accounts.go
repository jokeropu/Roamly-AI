package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrTaken    = errors.New("an account with this email exists")
	ErrPlanning = errors.New("a trip is still being planned")
)

const userColumns = `u.id, u.email, u.name, u.email_confirmed_at IS NOT NULL, u.password_hash IS NOT NULL, u.google_id IS NOT NULL`

func scanUser(row pgx.Row, more ...any) (User, error) {
	var u User
	err := row.Scan(append([]any{&u.ID, &u.Email, &u.Name, &u.Confirmed, &u.HasPassword, &u.HasGoogle}, more...)...)
	return u, missing(err)
}

func taken(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return ErrTaken
	}
	return err
}

// DevUser is for local testing only.
func (s *Store) DevUser(ctx context.Context, email, name string) (User, error) {
	return scanUser(s.Pool.QueryRow(ctx, `
		INSERT INTO users AS u (subject, email, name, email_confirmed_at) VALUES ('dev:' || $1, $1, $2, now())
		ON CONFLICT (subject) DO UPDATE SET email = EXCLUDED.email
		RETURNING `+userColumns, email, name))
}

// CreateAccount adds an account with a password. Its email is not confirmed yet.
func (s *Store) CreateAccount(ctx context.Context, email, name, passwordHash string) (User, error) {
	u, err := scanUser(s.Pool.QueryRow(ctx, `
		INSERT INTO users AS u (subject, email, name, password_hash)
		SELECT 'email:' || $1, $1, $2, $3
		WHERE NOT EXISTS (SELECT 1 FROM users WHERE lower(email) = $1 AND (google_id IS NOT NULL OR password_hash IS NOT NULL))
		RETURNING `+userColumns, email, name, passwordHash))
	if errors.Is(err, ErrNotFound) {
		return u, ErrTaken
	}
	return u, taken(err)
}

// GoogleUser finds or creates the account of a Google user, whose email Google has confirmed.
func (s *Store) GoogleUser(ctx context.Context, googleID, email, name string) (u User, err error) {
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		u, err = scanUser(tx.QueryRow(ctx, `
			UPDATE users u SET google_id = $1, email_confirmed_at = coalesce(email_confirmed_at, now()),
			                   email = CASE WHEN password_hash IS NULL THEN $2 ELSE email END,
			                   name = CASE WHEN name = '' THEN $3 ELSE name END
			WHERE google_id = $1 OR subject = $1 RETURNING `+userColumns, googleID, email, name))
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		// The email already has an account with a password. If its owner never confirmed the email, someone else may have
		// made it, so that password and its sessions stop working.
		var id string
		var confirmed bool
		err = tx.QueryRow(ctx, `
			SELECT id, email_confirmed_at IS NOT NULL FROM users
			WHERE lower(email) = $1 AND google_id IS NULL AND subject LIKE 'email:%' FOR UPDATE`, email).Scan(&id, &confirmed)
		if errors.Is(err, pgx.ErrNoRows) {
			u, err = scanUser(tx.QueryRow(ctx, `
				INSERT INTO users AS u (subject, google_id, email, name, email_confirmed_at) VALUES ($1, $1, $2, $3, now())
				RETURNING `+userColumns, googleID, email, name))
			return err
		}
		if err != nil {
			return err
		}
		if !confirmed {
			if err := dropAccess(ctx, tx, id, nil); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE users SET password_hash = NULL WHERE id = $1`, id); err != nil {
				return err
			}
		}
		u, err = scanUser(tx.QueryRow(ctx, `
			UPDATE users u SET google_id = $2, email_confirmed_at = coalesce(email_confirmed_at, now())
			WHERE id = $1 RETURNING `+userColumns, id, googleID))
		return err
	})
	return
}

// dropAccess ends every session except the given one, and every link that was sent by email.
func dropAccess(ctx context.Context, tx pgx.Tx, userID string, keep []byte) error {
	if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1 AND token_hash IS DISTINCT FROM $2`, userID, keep); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM email_links WHERE user_id = $1`, userID)
	return err
}

// PasswordUser returns the account that signs in with this email, and its password hash.
func (s *Store) PasswordUser(ctx context.Context, email string) (u User, hash string, err error) {
	u, err = scanUser(s.Pool.QueryRow(ctx, `
		SELECT `+userColumns+`, u.password_hash FROM users u WHERE lower(u.email) = $1 AND u.password_hash IS NOT NULL`, email), &hash)
	return
}

func (s *Store) PasswordHash(ctx context.Context, userID string) (hash string, err error) {
	err = s.Pool.QueryRow(ctx, `SELECT coalesce(password_hash, '') FROM users WHERE id = $1`, userID).Scan(&hash)
	return hash, missing(err)
}

// AccountByEmail finds an account that a password reset can go to. Test accounts have none.
func (s *Store) AccountByEmail(ctx context.Context, email string) (User, error) {
	return scanUser(s.Pool.QueryRow(ctx, `
		SELECT `+userColumns+` FROM users u WHERE lower(u.email) = $1 AND (u.password_hash IS NOT NULL OR u.google_id IS NOT NULL)
		ORDER BY u.password_hash IS NULL, u.created_at LIMIT 1`, email))
}

// SetPassword replaces the password and ends every other session.
func (s *Store) SetPassword(ctx context.Context, userID, passwordHash string, keepSession []byte) error {
	return taken(pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE users SET password_hash = $2 WHERE id = $1`, userID, passwordHash); err != nil {
			return err
		}
		return dropAccess(ctx, tx, userID, keepSession)
	}))
}

func (s *Store) SetName(ctx context.Context, userID, name string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE users SET name = $2 WHERE id = $1`, userID, name)
	return err
}

func (s *Store) EndOtherSessions(ctx context.Context, userID string, keep []byte) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1 AND token_hash <> $2`, userID, keep)
	return err
}

// SessionAge is how long ago the person signed in.
func (s *Store) SessionAge(ctx context.Context, hash []byte) (time.Duration, error) {
	var at time.Time
	err := s.Pool.QueryRow(ctx, `SELECT created_at FROM sessions WHERE token_hash = $1`, hash).Scan(&at)
	return time.Since(at), missing(err)
}

// CreateLink saves a link for an email. A new link replaces the older ones with the same purpose.
func (s *Store) CreateLink(ctx context.Context, hash []byte, userID, purpose string, ttl time.Duration) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM email_links WHERE expires_at < now() OR (user_id = $1 AND purpose = $2)`, userID, purpose); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO email_links (token_hash, user_id, purpose, expires_at) VALUES ($1, $2, $3, $4)`,
			hash, userID, purpose, time.Now().Add(ttl))
		return err
	})
}

// ConfirmEmail uses up a link. It must be opened by the person who is signed in to that account: otherwise somebody could
// sign up with another person's email and have them confirm it by accident.
func (s *Store) ConfirmEmail(ctx context.Context, hash []byte, userID string) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM email_links WHERE token_hash = $1 AND user_id = $2 AND purpose = 'confirm' AND expires_at > now()`, hash, userID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		_, err = tx.Exec(ctx, `UPDATE users SET email_confirmed_at = coalesce(email_confirmed_at, now()) WHERE id = $1`, userID)
		return err
	})
}

// ResetPassword uses up a link, sets the password and ends every session. The link also proves who owns the email.
func (s *Store) ResetPassword(ctx context.Context, hash []byte, passwordHash string) (u User, err error) {
	err = taken(pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var id string
		if err := tx.QueryRow(ctx, `DELETE FROM email_links WHERE token_hash = $1 AND purpose = 'reset' AND expires_at > now() RETURNING user_id`, hash).Scan(&id); err != nil {
			return missing(err)
		}
		if err := dropAccess(ctx, tx, id, nil); err != nil {
			return err
		}
		u, err = scanUser(tx.QueryRow(ctx, `
			UPDATE users u SET password_hash = $2, email_confirmed_at = coalesce(email_confirmed_at, now())
			WHERE id = $1 RETURNING `+userColumns, id, passwordHash))
		return err
	}))
	return
}

// DeleteAccount removes the person and everything saved for them.
func (s *Store) DeleteAccount(ctx context.Context, userID string, forget Forget) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		// The lock stops a new trip from starting meanwhile.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, userID); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT r.id::text, r.status IN ('queued','running') FROM runs r JOIN trips t ON t.id = r.trip_id WHERE t.user_id = $1`, userID)
		if err != nil {
			return err
		}
		var ids []string
		var id string
		var active, busy bool
		if _, err := pgx.ForEachRow(rows, []any{&id, &active}, func() error {
			ids, busy = append(ids, id), busy || active
			return nil
		}); err != nil {
			return err
		}
		if busy {
			return ErrPlanning
		}
		if err := forget(ctx, tx, ids); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `DELETE FROM users WHERE id = $1`, userID)
		return err
	})
}

// Attempts counts what was recorded for a key within the given time.
func (s *Store) Attempts(ctx context.Context, key []byte, within time.Duration) (n int, err error) {
	err = s.Pool.QueryRow(ctx, `SELECT count(*) FROM attempts WHERE key = $1 AND created_at > $2`, key, time.Now().Add(-within)).Scan(&n)
	return
}

func (s *Store) AddAttempt(ctx context.Context, keys ...[]byte) error {
	if _, err := s.Pool.Exec(ctx, `DELETE FROM attempts WHERE created_at < now() - interval '1 day'`); err != nil {
		return err
	}
	_, err := s.Pool.Exec(ctx, `INSERT INTO attempts (key) SELECT unnest($1::bytea[])`, keys)
	return err
}
