package atk004

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
)

// SupportedKinds is the published comparison model of ATK-004. Objects of
// other kinds (comments, grants, domains, composite types, functions,
// extensions, …) are not compared; statements touching them make the attack
// inconclusive and are listed in not_checked.
var SupportedKinds = []string{"schema", "table", "column", "constraint", "index", "sequence", "view", "trigger", "enum", "policy"}

// Snapshot maps a stable object identity ("<kind>:<schema>.<name>[.<sub>]")
// to its definition text in the supported model.
type Snapshot map[string]string

// userSchemas excludes system schemas.
const userSchemas = `n.nspname NOT IN ('pg_catalog', 'information_schema') AND n.nspname NOT LIKE 'pg_toast%' AND n.nspname NOT LIKE 'pg_temp%'`

// catalogQueries return (identity, definition) rows for each supported kind.
var catalogQueries = []string{
	// schema
	`SELECT 'schema:' || n.nspname, '' FROM pg_namespace n WHERE ` + userSchemas,
	// table: kind, persistence, row-level security enabled / forced
	`SELECT 'table:' || n.nspname || '.' || c.relname,
	        c.relkind::text || '|' || c.relpersistence::text || '|rls=' || c.relrowsecurity || '|force=' || c.relforcerowsecurity
	   FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
	  WHERE c.relkind IN ('r', 'p', 'f') AND ` + userSchemas,
	// column: type, nullability, default expression, identity, generated, collation (order excluded)
	`SELECT 'column:' || n.nspname || '.' || c.relname || '.' || a.attname,
	        format_type(a.atttypid, a.atttypmod) || '|notnull=' || a.attnotnull
	        || '|default=' || coalesce(pg_get_expr(d.adbin, d.adrelid), '')
	        || '|identity=' || a.attidentity::text || '|generated=' || a.attgenerated::text
	        || '|collation=' || coalesce(CASE WHEN a.attcollation <> t.typcollation THEN co.collname END, '')
	   FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid JOIN pg_namespace n ON n.oid = c.relnamespace
	   JOIN pg_type t ON t.oid = a.atttypid
	   LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
	   LEFT JOIN pg_collation co ON co.oid = a.attcollation
	  WHERE a.attnum > 0 AND NOT a.attisdropped AND c.relkind IN ('r', 'p', 'f', 'v', 'm') AND ` + userSchemas,
	// constraint: type, NOT VALID state, definition
	`SELECT 'constraint:' || n.nspname || '.' || c.relname || '.' || k.conname,
	        k.contype::text || '|validated=' || k.convalidated || '|' || pg_get_constraintdef(k.oid)
	   FROM pg_constraint k JOIN pg_class c ON c.oid = k.conrelid JOIN pg_namespace n ON n.oid = c.relnamespace
	  WHERE k.contype IN ('p', 'u', 'c', 'f', 'x') AND ` + userSchemas,
	// index: definition, validity
	`SELECT 'index:' || n.nspname || '.' || ci.relname, pg_get_indexdef(i.indexrelid) || '|valid=' || i.indisvalid
	   FROM pg_index i JOIN pg_class ci ON ci.oid = i.indexrelid JOIN pg_namespace n ON n.oid = ci.relnamespace
	  WHERE ` + userSchemas,
	// sequence: parameters (not the current value)
	`SELECT 'sequence:' || n.nspname || '.' || c.relname,
	        format_type(s.seqtypid, NULL) || '|start=' || s.seqstart || '|inc=' || s.seqincrement || '|min=' || s.seqmin
	        || '|max=' || s.seqmax || '|cycle=' || s.seqcycle
	   FROM pg_sequence s JOIN pg_class c ON c.oid = s.seqrelid JOIN pg_namespace n ON n.oid = c.relnamespace
	  WHERE ` + userSchemas,
	// view / materialized view: definition
	`SELECT 'view:' || n.nspname || '.' || c.relname, c.relkind::text || '|' || pg_get_viewdef(c.oid)
	   FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
	  WHERE c.relkind IN ('v', 'm') AND ` + userSchemas,
	// trigger: definition (user triggers only)
	`SELECT 'trigger:' || n.nspname || '.' || c.relname || '.' || tg.tgname, pg_get_triggerdef(tg.oid)
	   FROM pg_trigger tg JOIN pg_class c ON c.oid = tg.tgrelid JOIN pg_namespace n ON n.oid = c.relnamespace
	  WHERE NOT tg.tgisinternal AND ` + userSchemas,
	// enum: labels in order
	`SELECT 'enum:' || n.nspname || '.' || t.typname, string_agg(e.enumlabel, ',' ORDER BY e.enumsortorder)
	   FROM pg_enum e JOIN pg_type t ON t.oid = e.enumtypid JOIN pg_namespace n ON n.oid = t.typnamespace
	  WHERE ` + userSchemas + ` GROUP BY n.nspname, t.typname`,
	// row-level security policy
	`SELECT 'policy:' || p.schemaname || '.' || p.tablename || '.' || p.policyname,
	        p.permissive || '|' || p.cmd || '|' || array_to_string(p.roles, ',') || '|using=' || coalesce(p.qual, '')
	        || '|check=' || coalesce(p.with_check, '')
	   FROM pg_policies p`,
}

// TakeSnapshot reads the supported model of the connected database.
func TakeSnapshot(ctx context.Context, c *pgx.Conn) (Snapshot, error) {
	s := Snapshot{}
	for _, q := range catalogQueries {
		rows, err := c.Query(ctx, q)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id, def string
			if err := rows.Scan(&id, &def); err != nil {
				rows.Close()
				return nil, err
			}
			s[id] = def
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// Change is one difference between two snapshots.
type Change struct {
	Kind    string `json:"kind"` // missing | extra | changed (from the work copy's point of view)
	Object  string `json:"object"`
	RefDef  string `json:"ref,omitempty"`
	WorkDef string `json:"work,omitempty"`
}

func (c Change) String() string {
	if c.Kind == "changed" {
		return fmt.Sprintf("changed %s (%s -> %s)", c.Object, c.WorkDef, c.RefDef)
	}
	return c.Kind + " " + c.Object
}

// Diff compares the work copy with the reference by object identity:
// "missing" exists only in the reference, "extra" only in the work copy,
// "changed" in both with different definitions. Sorted by object.
func Diff(work, ref Snapshot) []Change {
	var out []Change
	for id, r := range ref {
		w, ok := work[id]
		switch {
		case !ok:
			out = append(out, Change{Kind: "missing", Object: id, RefDef: r})
		case w != r:
			out = append(out, Change{Kind: "changed", Object: id, RefDef: r, WorkDef: w})
		}
	}
	for id, w := range work {
		if _, ok := ref[id]; !ok {
			out = append(out, Change{Kind: "extra", Object: id, WorkDef: w})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Object < out[j].Object })
	return out
}

func describe(changes []Change) string {
	parts := make([]string, len(changes))
	for i, c := range changes {
		parts[i] = c.String()
	}
	return strings.Join(parts, "; ")
}
