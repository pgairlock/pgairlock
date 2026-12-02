package labtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// ScratchTemplate copies the lab template from, runs setup in the copy as the
// admin, and marks the copy a lab template (IS_TEMPLATE true,
// ALLOW_CONNECTIONS false). It returns the name, pgairlock_it_tpl_<rand>; the
// database is dropped when the test ends, whether it passes or fails.
func ScratchTemplate(t testing.TB, admin *pgx.Conn, from, setup string) string {
	t.Helper()
	ctx := context.Background()
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	name := "pgairlock_it_tpl_" + hex.EncodeToString(b)
	ident := pgx.Identifier{name}.Sanitize()
	cfg := admin.Config().Copy()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		c, err := pgx.ConnectConfig(ctx, cfg)
		if err != nil {
			t.Errorf("drop %s: %v", name, err)
			return
		}
		defer c.Close(ctx)
		for _, sql := range []string{"ALTER DATABASE " + ident + " IS_TEMPLATE false", "DROP DATABASE " + ident + " WITH (FORCE)"} {
			if _, err := c.Exec(ctx, sql); err != nil {
				t.Errorf("drop %s: %v", name, err)
			}
		}
	})
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+ident+" TEMPLATE "+pgx.Identifier{from}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	dc := cfg.Copy()
	dc.Database = name
	c, err := pgx.ConnectConfig(ctx, dc)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.PgConn().Exec(ctx, setup).ReadAll()
	_ = c.Close(ctx)
	if err != nil {
		t.Fatalf("setup of %s: %v", name, err)
	}
	if _, err := admin.Exec(ctx, "ALTER DATABASE "+ident+" IS_TEMPLATE true ALLOW_CONNECTIONS false"); err != nil {
		t.Fatal(err)
	}
	return name
}
