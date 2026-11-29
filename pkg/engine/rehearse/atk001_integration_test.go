//go:build integration

package rehearse_test

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	"github.com/pgairlock/pgairlock/pkg/engine/rehearse"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// rehearsalEvidence uses a unique change ID so concurrent workers cannot share
// clone names. The engine cleans up only clones owned by its lease.
func rehearsalEvidence(t *testing.T, sql string, queries ...attack.Query) proof.Proof {
	t.Helper()
	opts := golden.TestOptions
	a := admin(t, opts)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	res, err := rehearse.Run(ctx, rehearse.Options{
		Admin: a, Roles: roles(t, a), Template: opts.Database,
		ChangeID:    fmt.Sprintf("CR-%d-%d", os.Getpid(), time.Now().UnixNano()),
		FixtureSeed: int64(opts.Seed), HoldMS: 1000,
		Forward: rehearse.File{Name: "V22__compatibility.sql", SQL: sql}, OldQueries: queries,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Proof.Trials) != 2 {
		t.Fatalf("want both rehearsal trials, got %d", len(res.Proof.Trials))
	}
	for _, trial := range res.Proof.Trials {
		if !trial.MigrationCompleted {
			t.Fatalf("migration failed in %s trial: %s", trial.Kind, trial.MigrationError)
		}
	}
	return res.Proof
}

func v1Query(t *testing.T, id, filename string) attack.Query {
	t.Helper()
	sql, err := os.ReadFile("../../../lab/queries/v1/" + filename)
	if err != nil {
		t.Fatal(err)
	}
	return attack.Query{ID: id, SQL: string(sql)}
}

func assertATK001(t *testing.T, p proof.Proof, status proof.AttackStatus, reportParts ...string) {
	t.Helper()
	for _, a := range p.Attacks {
		if a.ID != "ATK-001" {
			continue
		}
		t.Logf("ATK-001 %s: %s", a.Status, a.Report)
		if a.Status != status {
			t.Fatalf("status = %s, want %s: %s", a.Status, status, a.Report)
		}
		for _, part := range reportParts {
			if !strings.Contains(a.Report, part) {
				t.Errorf("report %q does not contain %q", a.Report, part)
			}
		}
		if len(a.Evidence) == 0 {
			t.Fatal("ATK-001 has no observation evidence")
		}
		for _, id := range a.Evidence {
			found := false
			for _, o := range p.Observations {
				if o.ID == id && o.Type == "old_app_query_errors" && o.Error == "" {
					found = true
				}
			}
			if !found {
				t.Errorf("missing query-error observation %s", id)
			}
		}
		return
	}
	t.Fatal("proof contains no ATK-001 result")
}

func TestATK001_RenameNamedBreak(t *testing.T) {
	p := rehearsalEvidence(t, "ALTER TABLE customers RENAME COLUMN name TO full_name;",
		v1Query(t, "q001", "q001_customer_by_id.sql"))
	assertATK001(t, p, proof.AttackBroke, "q001", "42703", "name")
}

func TestATK001_NotNullInsert(t *testing.T) {
	for _, dropDefault := range []bool{false, true} {
		name := "default_held"
		if dropDefault {
			name = "dropped_default_broke"
		}
		t.Run(name, func(t *testing.T) {
			// DEFAULT populates existing rows; SET NOT NULL schedules ATK-001.
			// Dropping the default afterwards leaves existing rows valid but makes
			// q003's INSERT (which omits tenant_id) reproducibly fail with 23502.
			sql := "ALTER TABLE customer_interactions ADD COLUMN tenant_id int DEFAULT 0;\n" +
				"ALTER TABLE customer_interactions ALTER COLUMN tenant_id SET NOT NULL;\n"
			if dropDefault {
				sql += "ALTER TABLE customer_interactions ALTER COLUMN tenant_id DROP DEFAULT;\n"
			}
			p := rehearsalEvidence(t, sql, v1Query(t, "q003", "q003_insert_interaction.sql"))
			if dropDefault {
				assertATK001(t, p, proof.AttackBroke, "q003", "23502", "tenant_id")
			} else {
				assertATK001(t, p, proof.AttackHeld, "got 0")
			}
		})
	}
}
