// Package atk001 is ATK-001: queries of the previous application version run
// against the schema after the migration.
package atk001

import (
	"context"
	"embed"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// ID is the attack id.
const ID = "ATK-001"

// Invariant is the invariant this attack checks.
const Invariant = "old_app_queries_ok"

//go:embed doc.md bad.sql good.sql
var files embed.FS

type atk struct{}

func init() { attack.Register(atk{}) }

func (atk) ID() string { return ID }

func (atk) Fixtures() attack.Fixtures {
	read := func(n string) string { b, _ := files.ReadFile(n); return string(b) }
	return attack.Fixtures{Doc: read("doc.md"), Bad: read("bad.sql"), Good: read("good.sql")}
}

// Subjects: ATK-001 runs once for the plan (subject "") when any statement requires it.
func (atk) Subjects(p plan.Plan) []string {
	if p.Requires(ID) {
		return []string{""}
	}
	return nil
}

// references reports whether query text mentions table (schema-qualified name, matched by its relation name).
func references(sql, table string) bool {
	rel := table
	if i := strings.LastIndexByte(table, '.'); i >= 0 {
		rel = table[i+1:]
	}
	return regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(rel) + `\b`).MatchString(sql)
}

// Run applies the migration on a fresh clone, then runs every catalog query
// that references a touched table, each inside BEGIN … ROLLBACK. Held: 0
// errors. Broke: any error; the report names query id and SQLSTATE.
func selectQueries(env attack.Env) []attack.Query {
	var selected []attack.Query
	for _, q := range env.OldQueries {
		for _, t := range env.Plan.Subjects() {
			if references(q.SQL, t) {
				selected = append(selected, q)
				break
			}
		}
	}
	return selected
}

func (atk) Params(env attack.Env, _ string) proof.AttackParams {
	ids := []any{}
	for _, q := range selectQueries(env) {
		ids = append(ids, q.ID)
	}
	return proof.AttackParams{"query_ids": ids}
}

func (atk) Invariant(string) string { return Invariant }

func (a atk) Run(ctx context.Context, env attack.Env, subject string) proof.Attack {
	res := proof.Attack{ID: ID, Origin: proof.OriginCatalog, Params: a.Params(env, subject), Invariant: a.Invariant(subject)}
	selected := selectQueries(env)
	finish := func(f facts) proof.Attack {
		f.selected = len(selected)
		res.Status, res.Report = decide(f)
		return res
	}
	if len(selected) == 0 {
		return finish(facts{})
	}
	cfg, drop, err := env.NewClone(ctx, "atk001")
	if err != nil {
		return finish(facts{stopped: "no clone: " + err.Error()})
	}
	defer func() { _ = drop() }()
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return finish(facts{stopped: err.Error()})
	}
	defer c.Close(ctx)
	if m := env.Migrate(ctx, c); !m.Completed {
		return finish(facts{migrationFailed: true, sqlState: m.SQLState})
	}
	start := time.Now()
	var broken []string
	for _, q := range selected {
		_, err := c.PgConn().Exec(ctx, "BEGIN; "+q.SQL+";").ReadAll()
		_, _ = c.PgConn().Exec(ctx, "ROLLBACK").ReadAll()
		if err != nil {
			code := "?"
			var pe *pgconn.PgError
			if errors.As(err, &pe) {
				code = pe.Code + " " + pe.Message
			}
			broken = append(broken, q.ID+": "+code)
		}
	}
	o := env.Add(proof.Observation{Type: "old_app_query_errors", Subject: strings.Join(env.Plan.Subjects(), ","),
		Value: attack.Num(float64(len(broken))), ScheduledAt: attack.Ts(start), StartedAt: attack.Ts(start), SHA: attack.SHA(broken)})
	res.Evidence = []string{o}
	return finish(facts{broken: broken})
}
