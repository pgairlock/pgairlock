// Package pgcancel sets what a cancelled context does to a pgx session.
//
// pgx's default only sets an immediate socket deadline: the call returns and
// the connection is closed on the client, but the server backend keeps
// running the statement. A cancelled ALTER TABLE waiting for a lock then
// completes on the clone after the caller returned. Server makes a cancelled
// call send a Postgres cancel request and wait (up to Grace) for the server
// to answer it, so the call returns only after the statement stopped (or
// finished first) and the connection stays usable.
package pgcancel

import (
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgconn/ctxwatch"
)

// Grace bounds how long a cancelled call waits for the server to answer the
// cancel request. Past it the connection is closed on the client as with the
// pgx default; a clone's sessions are then ended by its DROP DATABASE WITH (FORCE).
const Grace = 3 * time.Second

// Server makes cancelling a call's context send a cancel request to the
// server (pgconn.CancelRequestContextWatcherHandler). It returns cfg.
func Server(cfg *pgx.ConnConfig) *pgx.ConnConfig {
	cfg.BuildContextWatcherHandler = func(c *pgconn.PgConn) ctxwatch.Handler {
		return &pgconn.CancelRequestContextWatcherHandler{Conn: c, DeadlineDelay: Grace}
	}
	return cfg
}

// Client restores the pgx default (an immediate client-side deadline, no
// cancel request), for sessions whose client deadline must stay exact and
// whose statements the server bounds itself (statement_timeout). It returns cfg.
func Client(cfg *pgx.ConnConfig) *pgx.ConnConfig {
	cfg.BuildContextWatcherHandler = func(c *pgconn.PgConn) ctxwatch.Handler {
		return &pgconn.DeadlineContextWatcherHandler{Conn: c.Conn()}
	}
	return cfg
}
