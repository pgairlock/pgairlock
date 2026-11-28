//go:build integration

package probe

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/pkg/engine/clone"
)

func cloneCfg(t *testing.T, name string) *pgx.ConnConfig {
	t.Helper()
	dsn := os.Getenv("PGAIRLOCK_TEST_DSN")
	if dsn == "" {
		t.Skip("PGAIRLOCK_TEST_DSN not set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := golden.EnsureTestTemplate(ctx, admin); err != nil {
		t.Fatal(err)
	}
	name = clone.Prefix + name
	if _, err := clone.CreateFromTemplate(ctx, admin, golden.TestTemplate, name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := clone.Drop(ctx, admin, name); err != nil {
			t.Errorf("drop: %v", err)
		}
		_ = admin.Close(ctx)
	})
	cfg := admin.Config().Copy()
	cfg.Database = name
	return cfg
}

// A probe whose connection breaks records the failure and replaces the
// connection before the next sample, instead of failing forever or silently.
func TestBrokenConnectionIsReplacedBeforeNextSample(t *testing.T) {
	cfg := cloneCfg(t, "it_probe_broken")
	ctx := context.Background()
	for _, k := range []Kind{Read, Write} {
		p, err := newRunning(ctx, cfg, Target{Kind: k, Table: "customer_interactions", Key: golden.SentinelID, Column: "kind"}, DefaultStatementTimeout)
		if err != nil {
			t.Fatal(err)
		}
		// Simulate a network failure: close the socket underneath pgx.
		_ = p.conn.PgConn().Conn().Close()
		s1 := p.sampleOnce(time.Now())
		s2 := p.sampleOnce(time.Now())
		p.close()
		if s1.Err == nil {
			t.Fatalf("%s: sample on a lost connection must record an error", k)
		}
		if s2.Err != nil {
			t.Fatalf("%s: connection was not replaced before the next sample: %v", k, s2.Err)
		}
	}
}
