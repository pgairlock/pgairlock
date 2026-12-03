package rehearse

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

// prepareClone hands a fresh clone to the least-privilege roles, as the admin:
//   - the rehearse role owns the database, the public schema, the migration
//     source's default schema (schema, when not empty; it must exist) and every
//     relation of the user schemas (it can change the schema of this clone and
//     nothing else; it is not a superuser and has no dangerous predefined role);
//   - CONNECT on the clone is revoked from PUBLIC and granted to the probe role;
//   - the probe role gets USAGE on those schemas and SELECT(id), UPDATE(id) on the hot
//     tables only: enough to read and touch the sentinel row, nothing else.
//
// Objects other than schemas and relations (functions, types) keep their
// template owner; the lab template has none.
func prepareClone(ctx context.Context, admin *pgx.Conn, name string, roles Roles, schema string, hot []string, statementLog func(string)) error {
	db := pgx.Identifier{name}.Sanitize()
	reh := pgx.Identifier{roles.Rehearse.User}.Sanitize()
	prb := pgx.Identifier{roles.Probe.User}.Sanitize()
	for _, sql := range []string{
		"ALTER DATABASE " + db + " OWNER TO " + reh,
		"REVOKE ALL ON DATABASE " + db + " FROM PUBLIC",
		"GRANT CONNECT ON DATABASE " + db + " TO " + prb,
	} {
		if _, err := admin.Exec(ctx, sql); err != nil {
			return fmt.Errorf("%s: %w", sql, err)
		}
	}
	cfg := admin.Config().Copy()
	cfg.Database = name
	if statementLog != nil {
		cfg.Tracer = logTracer{statementLog}
	}
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return err
	}
	defer c.Close(ctx)
	owner := strings.ReplaceAll(roles.Rehearse.User, "'", "''")
	stmts := []string{
		"ALTER SCHEMA public OWNER TO " + reh,
		// Tables (with their linked sequences and indexes), views, then free-standing sequences.
		fmt.Sprintf(`DO $$ DECLARE r record; BEGIN
  FOR r IN SELECT n.nspname, c.relname, c.relkind FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE n.nspname NOT IN ('pg_catalog', 'information_schema') AND n.nspname NOT LIKE 'pg_toast%%' AND n.nspname NOT LIKE 'pg_temp%%'
      AND c.relkind IN ('r', 'p', 'v', 'm', 'f') LOOP
    EXECUTE format('ALTER TABLE %%I.%%I OWNER TO %%I', r.nspname, r.relname, '%[1]s');
  END LOOP;
  FOR r IN SELECT n.nspname, c.relname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE n.nspname NOT IN ('pg_catalog', 'information_schema') AND c.relkind = 'S'
      AND c.relowner <> (SELECT oid FROM pg_roles WHERE rolname = '%[1]s') LOOP
    EXECUTE format('ALTER SEQUENCE %%I.%%I OWNER TO %%I', r.nspname, r.relname, '%[1]s');
  END LOOP;
END $$`, owner),
		"GRANT USAGE ON SCHEMA public TO " + prb,
	}
	if schema != "" {
		var exists bool
		if err := c.QueryRow(ctx, "SELECT EXISTS (SELECT FROM pg_namespace WHERE nspname = $1)", schema).Scan(&exists); err != nil {
			return err
		}
		if !exists { // the search path would skip it and unqualified names would mean public
			return fmt.Errorf("the migration tool's default schema %q does not exist in the lab template; create it there first", schema)
		}
		s := pgx.Identifier{schema}.Sanitize()
		stmts = append(stmts, "ALTER SCHEMA "+s+" OWNER TO "+reh, "GRANT USAGE ON SCHEMA "+s+" TO "+prb)
	}
	for _, sql := range stmts {
		if _, err := c.Exec(ctx, sql); err != nil {
			return fmt.Errorf("%s: %w", firstLine(sql), err)
		}
	}
	// Probe grants only on hot tables that exist before the migration (a
	// migration may name a table that does not exist; it then fails on its own).
	for _, t := range hot {
		var exists bool
		if err := c.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, ident(t)).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			continue
		}
		if _, err := c.Exec(ctx, "GRANT SELECT (id), UPDATE (id) ON "+ident(t)+" TO "+prb); err != nil {
			return fmt.Errorf("grant probe on %s: %w", t, err)
		}
	}
	return nil
}

func firstLine(s string) string {
	l, _, _ := strings.Cut(s, "\n")
	return l
}
