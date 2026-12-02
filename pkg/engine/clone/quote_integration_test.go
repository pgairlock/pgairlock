//go:build integration

package clone

import (
	"context"
	"fmt"
	"math/rand/v2"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
)

// statementLog records every statement a connection sends (the client-side
// statement log of the lab session).
type statementLog struct {
	mu   sync.Mutex
	sqls []string
}

func (s *statementLog) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	s.mu.Lock()
	s.sqls = append(s.sqls, d.SQL)
	s.mu.Unlock()
	return ctx
}
func (s *statementLog) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func (s *statementLog) all() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.sqls...)
}

// hostileNames are names with a quote, a semicolon, a comment marker and
// newlines: if any of them were spliced into SQL as text, the statement would
// change meaning. Every name carries a per-run suffix, so the test never
// touches a database it did not create (review #82).
type hostileNames struct {
	template, clone, canary string
}

func newHostileNames() hostileNames {
	run := fmt.Sprintf("%08x", rand.Uint32())
	canary := "canary_q" + run
	return hostileNames{
		template: "pgairlock_tpl_q" + run + "\"; DROP DATABASE " + canary + "; --\nx",
		clone:    Prefix + "q" + run + "\"; SELECT 1;\n-- y",
		canary:   canary,
	}
}

var (
	quotedIdent = `"(?:[^"]|"")+"`
	// The only lab statements the clone code may send: fixed templates with quoted identifiers
	// (no STRATEGY clause on PostgreSQL 14, which has no such option).
	cloneTemplates = []*regexp.Regexp{
		regexp.MustCompile(`\A` + `CREATE DATABASE ` + quotedIdent + ` TEMPLATE ` + quotedIdent + `( STRATEGY FILE_COPY)?\z`),
		regexp.MustCompile(`\A` + `DROP DATABASE IF EXISTS ` + quotedIdent + `( WITH \(FORCE\))?\z`),
	}
)

// hostileSetup creates the hostile template and the canary under fresh
// per-run names. It never drops a database that exists before it runs; the
// cleanup drops only the databases this run created (and the clone, whose
// name is unique to this run too).
func hostileSetup(t *testing.T, a *pgx.Conn) hostileNames {
	t.Helper()
	ctx := context.Background()
	n := newHostileNames()
	var created []string
	t.Cleanup(func() {
		for _, db := range append([]string{n.clone}, created...) {
			if db != n.clone || dbExists(t, a, db) {
				_, _ = a.Exec(context.Background(), "ALTER DATABASE "+pgx.Identifier{db}.Sanitize()+" IS_TEMPLATE false")
				if _, err := a.Exec(context.Background(), "DROP DATABASE IF EXISTS "+pgx.Identifier{db}.Sanitize()+" WITH (FORCE)"); err != nil {
					t.Errorf("cleanup %q: %v", db, err)
				}
			}
		}
	})
	for _, db := range []string{n.template, n.canary} {
		if _, err := a.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{db}.Sanitize()); err != nil {
			t.Fatal(err) // a name taken by someone else: fail, never drop it
		}
		created = append(created, db)
	}
	if _, err := a.Exec(ctx, "ALTER DATABASE "+pgx.Identifier{n.template}.Sanitize()+" IS_TEMPLATE true ALLOW_CONNECTIONS false"); err != nil {
		t.Fatal(err)
	}
	return n
}

func checkStatements(t *testing.T, log []string, ddlPrefixes ...string) {
	t.Helper()
	for _, s := range log {
		isDDL := false
		for _, p := range ddlPrefixes {
			if strings.HasPrefix(s, p) {
				isDDL = true
			}
		}
		if !isDDL {
			if strings.Contains(s, "canary_q") || strings.Contains(s, "SELECT 1;") { // every run's canary starts with canary_q
				t.Errorf("hostile text reached a non-DDL statement: %q", s)
			}
			continue // parameterized catalog and lease statements
		}
		ok := false
		for _, re := range cloneTemplates {
			ok = ok || re.MatchString(s)
		}
		if !ok {
			t.Errorf("DDL is not a fixed template with quoted identifiers: %q", s)
		}
	}
}

// Identifier quoting regression (#66): hostile template and clone names go
// through pgx.Identifier.Sanitize; the statement log contains only the fixed
// templates; nothing else is created or dropped.
func TestCloneQuotesHostileIdentifiers(t *testing.T) {
	a := adminConn(t)
	ctx := context.Background()
	n := hostileSetup(t, a)
	hostileTemplate, hostileClone, canaryDB := n.template, n.clone, n.canary

	t.Run("lease", func(t *testing.T) {
		log := &statementLog{}
		cfg := testConfig(t, "quote")
		dsn := testDSN(t)
		cfg.Connect = func(ctx context.Context) (*pgx.Conn, error) {
			c, err := pgx.ParseConfig(dsn)
			if err != nil {
				return nil, err
			}
			c.Tracer = log
			return pgx.ConnectConfig(ctx, c)
		}
		err := WithLease(ctx, cfg, func(ctx context.Context, l *Lease) error {
			if _, err := l.CreateClone(ctx, hostileTemplate, hostileClone); err != nil {
				return err
			}
			if !dbExists(t, a, hostileClone) || !dbExists(t, a, canaryDB) {
				t.Error("the clone must exist under its exact hostile name and the canary must survive")
			}
			return l.DropClone(ctx, hostileClone)
		})
		if err != nil {
			t.Fatal(err)
		}
		checkStatements(t, log.all(), "CREATE DATABASE", "DROP DATABASE")
	})

	t.Run("CreateFromTemplate", func(t *testing.T) {
		log := &statementLog{}
		c, err := pgx.ParseConfig(testDSN(t))
		if err != nil {
			t.Fatal(err)
		}
		c.Tracer = log
		admin, err := pgx.ConnectConfig(ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		defer admin.Close(ctx)
		if _, err := CreateFromTemplate(ctx, admin, hostileTemplate, hostileClone); err != nil {
			t.Fatal(err)
		}
		if !dbExists(t, a, hostileClone) || !dbExists(t, a, canaryDB) {
			t.Error("the clone must exist under its exact hostile name and the canary must survive")
		}
		if err := Drop(ctx, admin, hostileClone); err != nil {
			t.Fatal(err)
		}
		checkStatements(t, log.all(), "CREATE DATABASE", "DROP DATABASE")
	})
	if !dbExists(t, a, canaryDB) || !dbExists(t, a, hostileTemplate) {
		t.Fatal("hostile names changed the meaning of clone SQL")
	}
}

// Review #82: the hostile setup must not drop a database it did not create,
// such as one that happens to carry the canary's old fixed name.
func TestHostileSetupKeepsForeignDatabases(t *testing.T) {
	a := adminConn(t)
	ctx := context.Background()
	const foreign = "canary_q"
	if dbExists(t, a, foreign) {
		t.Skipf("%s exists already; not touching it", foreign)
	}
	if _, err := a.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{foreign}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = a.Exec(context.Background(), "DROP DATABASE IF EXISTS "+pgx.Identifier{foreign}.Sanitize()+" WITH (FORCE)")
	}()
	t.Run("setup", func(t *testing.T) { hostileSetup(t, a) })
	if !dbExists(t, a, foreign) {
		t.Fatal("hostileSetup dropped a database it did not create")
	}
}
