//go:build integration

package clone

import (
	"context"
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

// Names with a quote, a semicolon, a comment marker and newlines: if any of
// them were spliced into SQL as text, the statement would change meaning.
const (
	hostileTemplate = "pgairlock_tpl_q\"; DROP DATABASE canary_q; --\nx"
	hostileClone    = Prefix + "q\"; SELECT 1;\n-- y"
	canaryDB        = "canary_q"
)

var (
	quotedIdent = `"(?:[^"]|"")+"`
	// The only lab statements the clone code may send: fixed templates with quoted identifiers.
	cloneTemplates = []*regexp.Regexp{
		regexp.MustCompile(`\A` + `CREATE DATABASE ` + quotedIdent + ` TEMPLATE ` + quotedIdent + ` STRATEGY FILE_COPY\z`),
		regexp.MustCompile(`\A` + `DROP DATABASE IF EXISTS ` + quotedIdent + `( WITH \(FORCE\))?\z`),
	}
)

func hostileSetup(t *testing.T, a *pgx.Conn) {
	t.Helper()
	ctx := context.Background()
	for _, db := range []string{hostileTemplate, canaryDB} {
		_, _ = a.Exec(ctx, "ALTER DATABASE "+pgx.Identifier{db}.Sanitize()+" IS_TEMPLATE false")
		_, _ = a.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{db}.Sanitize()+" WITH (FORCE)")
	}
	_, _ = a.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{hostileClone}.Sanitize()+" WITH (FORCE)")
	for _, db := range []string{hostileTemplate, canaryDB} {
		if _, err := a.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{db}.Sanitize()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.Exec(ctx, "ALTER DATABASE "+pgx.Identifier{hostileTemplate}.Sanitize()+" IS_TEMPLATE true ALLOW_CONNECTIONS false"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, db := range []string{hostileClone, hostileTemplate, canaryDB} {
			_, _ = a.Exec(context.Background(), "ALTER DATABASE "+pgx.Identifier{db}.Sanitize()+" IS_TEMPLATE false")
			_, _ = a.Exec(context.Background(), "DROP DATABASE IF EXISTS "+pgx.Identifier{db}.Sanitize()+" WITH (FORCE)")
		}
	})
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
			if strings.Contains(s, "canary_q") || strings.Contains(s, "SELECT 1;") {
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
	hostileSetup(t, a)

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
