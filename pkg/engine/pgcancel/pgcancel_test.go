package pgcancel

import (
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestHandlers(t *testing.T) {
	cfg, err := pgx.ParseConfig("postgres://u@127.0.0.1:55432/db")
	if err != nil {
		t.Fatal(err)
	}
	h := Server(cfg).BuildContextWatcherHandler(&pgconn.PgConn{})
	if c, ok := h.(*pgconn.CancelRequestContextWatcherHandler); !ok || c.DeadlineDelay != Grace {
		t.Fatalf("Server: handler %T %+v, want a cancel request with a %v deadline delay", h, h, Grace)
	}
	// Copies keep the handler (every clone session is derived with Copy).
	if _, ok := cfg.Copy().BuildContextWatcherHandler(&pgconn.PgConn{}).(*pgconn.CancelRequestContextWatcherHandler); !ok {
		t.Fatal("Copy dropped the server-cancel handler")
	}
	if h := Client(cfg).BuildContextWatcherHandler(&pgconn.PgConn{}); func() bool { _, ok := h.(*pgconn.DeadlineContextWatcherHandler); return !ok }() {
		t.Fatalf("Client: handler %T, want the pgx default deadline handler", h)
	}
}
