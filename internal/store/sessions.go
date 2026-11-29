package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// CreateSession stores a server-side session by the hash of its cookie value.
func (s *Store) CreateSession(ctx context.Context, userID int64, hash []byte, expires time.Time) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, $3)`, hash, userID, expires)
	return err
}

// SessionUser returns the user of a live session (not expired, not revoked,
// user not disabled), or ErrNotFound.
func (s *Store) SessionUser(ctx context.Context, hash []byte, now time.Time) (int64, error) {
	var uid int64
	err := s.pool.QueryRow(ctx, `SELECT s.user_id FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = $1 AND s.revoked_at IS NULL AND s.expires_at > $2 AND u.disabled_at IS NULL`, hash, now).Scan(&uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	return uid, err
}

// RevokeSession ends a session (logout).
func (s *Store) RevokeSession(ctx context.Context, hash []byte) error {
	_, err := s.pool.Exec(ctx, `UPDATE sessions SET revoked_at = now() WHERE token_hash = $1 AND revoked_at IS NULL`, hash)
	return err
}

// RevokeToken revokes an API token. Authorization (owner or team DBA) is the caller's.
func (s *Store) RevokeToken(ctx context.Context, a Actor, tokenID int64) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		var projectID int64
		err := tx.QueryRow(ctx, `UPDATE api_tokens SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL
			RETURNING project_id`, tokenID).Scan(&projectID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		return audit(ctx, tx, a, AuditEntry{Action: "token.revoke", ResourceKind: "token", ResourceID: id(tokenID), ProjectID: &projectID})
	})
}

// DisableUser blocks a user: sessions stop resolving and Roles returns
// nothing, so the user's tokens can no longer see any project.
func (s *Store) DisableUser(ctx context.Context, a Actor, userID int64) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE users SET disabled_at = now() WHERE id = $1 AND disabled_at IS NULL`, userID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return audit(ctx, tx, a, AuditEntry{Action: "user.disable", ResourceKind: "user", ResourceID: id(userID)})
	})
}

// RecordFailedLogin records an anonymous denial without accepting credentials or
// a user ID, so the audit payload cannot reveal whether an account exists.
func (s *Store) RecordFailedLogin(ctx context.Context, requestID string) error {
	return s.RecordAudit(ctx, Actor{Kind: ActorSystem, Name: "anonymous", RequestID: requestID},
		AuditEntry{Action: "session.login", ResourceKind: "session", Result: "denied", ErrorCode: "unauthenticated"})
}
