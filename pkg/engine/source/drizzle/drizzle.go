// Package drizzle reads Drizzle Kit 0.31 migrations (PostgreSQL dialect) and
// builds the execution script drizzle-orm 0.45's migrator runs (migration
// sources spec, "Tool-specific rules → Drizzle"; research section 3).
// Anything the adapter cannot establish exactly is a `*source.SemanticsError`
// naming the file and the reason; no proof is written.
//
// # Supported versions
//
// drizzle-orm 0.45 releases (the migrator) with drizzle-kit 0.31, PostgreSQL
// dialect, drivers node-postgres (package `pg`) and postgres-js (package
// `postgres`). The drizzle-orm version comes from the nearest lockfile at or
// above `--dir` (`package-lock.json`, `pnpm-lock.yaml` or `yarn.lock`, searched
// up to the repository root), or from `--tool-version` when no lockfile locks
// it; a `--tool-version` that differs from the locked version is refused. The
// drizzle-kit version is checked when a lockfile locks it. The behaviour was
// checked with drizzle-kit 0.31.11, drizzle-orm 0.45.4, pg 8.23.1 and postgres
// 3.4.10.
//
// # Layout
//
// `--dir` is the migrations folder (the drizzle config's `out`). It holds
// `meta/_journal.json` (journal version 7, dialect `postgresql`) and one
// `<tag>.sql` per journal entry. The driver is read from the dependencies in
// the nearest `package.json` at or above `--dir`.
//
// The migrator follows the journal in array order, reads `<tag>.sql`, and
// splits it on `--> statement-breakpoint` with no other parsing.
// `--pending after:<tag>` selects the entries after that tag; the default is
// all of them.
//
// `--pending history` reads `drizzle.__drizzle_migrations` and selects as the
// migrator does: the entries whose journal "when" is greater than the largest
// applied created_at. Drizzle silently skips an unapplied entry whose "when" is
// not newer: it is not rehearsed, and the proof carries a warning that names it.
//
// # Transactions
//
// Every chunk of every pending migration runs as one call inside one
// transaction for the whole run (drizzle-orm/src/pg-core/dialect.ts). There is
// no opt-out, so `CREATE INDEX CONCURRENTLY` always fails. Both supported
// drivers send a query without parameters through the simple protocol, so a
// chunk with several statements is one call.
//
// # Refused
//
//   - drizzle-orm 1.x (Drizzle v1), pre-releases and any version other than
//     0.45; drizzle-kit other than 0.31.
//   - no lockfile that locks drizzle-orm and no `--tool-version`.
//   - the Drizzle v1 layout (`<timestamp>_<name>/migration.sql`, no journal),
//     and a missing `meta/_journal.json`.
//   - a journal with another dialect or version, a tag that is not a file name
//     in the folder, or a tag that appears twice.
//   - no `package.json`, no PostgreSQL driver in its dependencies, more than
//     one database driver, or a driver other than `pg` and `postgres` (for
//     example neon, vercel-postgres, pglite, aws-data-api).
//   - with `--pending history`: a history row without created_at, and another
//     table that looks like Drizzle's history (a custom migrations table or
//     schema).
package drizzle

// The package comment above is the generated docs page for --from drizzle
// (cmd/docsgen, sources/drizzle.md): keep its sections true to the code.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/script"
	"github.com/pgairlock/pgairlock/pkg/engine/source"
	"github.com/pgairlock/pgairlock/pkg/engine/source/npm"
)

// Adapter is the Drizzle Kit source adapter.
type Adapter struct{}

// Tool implements source.Adapter.
func (Adapter) Tool() string { return "drizzle" }

const (
	journalPath = "meta/_journal.json"
	breakpoint  = "--> statement-breakpoint"
)

// drivers maps the PostgreSQL driver packages drizzle-kit can migrate with to
// their names; only the transactional ones in supported are accepted.
var drivers = map[string]string{
	"pg":                        "node-postgres",
	"postgres":                  "postgres-js",
	"@neondatabase/serverless":  "neon",
	"@vercel/postgres":          "vercel-postgres",
	"@electric-sql/pglite":      "pglite",
	"@aws-sdk/client-rds-data":  "aws-data-api",
	"@xata.io/client":           "xata-http",
	"@planetscale/database":     "planetscale",
	"@prisma/adapter-pg":        "prisma-pg",
	"@tidbcloud/serverless":     "tidb",
	"@libsql/client":            "libsql",
	"@op-engineering/op-sqlite": "op-sqlite",
}

var supported = []string{"node-postgres", "postgres-js"}

type journal struct {
	Version string `json:"version"`
	Dialect string `json:"dialect"`
	Entries []struct {
		Tag  string `json:"tag"`
		When int64  `json:"when"`
	} `json:"entries"`
}

// Load implements source.Adapter. opts.Dir is the migrations folder (the
// drizzle config's "out").
func (Adapter) Load(opts source.Options) (source.Result, error) {
	src := source.Source{Tool: "drizzle", Config: map[string]string{}}
	if err := resolveVersions(opts, &src); err != nil {
		return source.Result{}, err
	}
	if err := resolveDriver(opts.Dir, &src); err != nil {
		return source.Result{}, err
	}
	raw, err := os.ReadFile(filepath.Join(opts.Dir, filepath.FromSlash(journalPath)))
	if errors.Is(err, fs.ErrNotExist) {
		if v1Layout(opts.Dir) {
			return source.Result{}, source.Errorf("", 0, "this is the Drizzle v1 layout (<timestamp>_<name>/migration.sql, no journal); Drizzle v1 is not supported (supported: drizzle-kit 0.31)")
		}
		return source.Result{}, source.Errorf(journalPath, 0, "missing: drizzle-kit 0.31 writes it in the migrations folder; is --dir that folder?")
	}
	if err != nil {
		return source.Result{}, source.Errorf(journalPath, 0, "read: %v", err)
	}
	src.Files = append(src.Files, file(journalPath, raw))
	var j journal
	if err := json.Unmarshal(raw, &j); err != nil {
		return source.Result{}, source.Errorf(journalPath, 0, "%v", err)
	}
	if j.Dialect != "postgresql" {
		return source.Result{}, source.Errorf(journalPath, 0, "dialect %q: only postgresql is supported", j.Dialect)
	}
	if j.Version != "7" {
		return source.Result{}, source.Errorf(journalPath, 0, "journal version %q: drizzle-kit 0.31 writes version 7", j.Version)
	}
	var tags []string
	for _, e := range j.Entries {
		if e.Tag == "" || e.Tag != filepath.Base(e.Tag) || strings.ContainsAny(e.Tag, `/\`) || e.Tag == "." || e.Tag == ".." {
			return source.Result{}, source.Errorf(journalPath, 0, "tag %q is not a file name in the migrations folder", e.Tag)
		}
		if slices.Contains(tags, e.Tag) {
			return source.Result{}, source.Errorf(journalPath, 0, "tag %s appears twice", e.Tag)
		}
		tags = append(tags, e.Tag)
	}
	first := 0
	if a := opts.Pending.After; a != "" {
		i := slices.Index(tags, a)
		if i < 0 {
			return source.Result{}, source.Errorf(journalPath, 0, "pending after:%s: no journal entry with that tag", a)
		}
		first = i + 1
	}
	pending := tags[first:]
	if opts.Pending.History {
		if pending, src.Warnings, err = selectHistory(j, opts.Pending.Applied); err != nil {
			return source.Result{}, err
		}
		src.Config["pending"], src.Config["history.table"] = "history", opts.Pending.Applied.Table.String()
	}
	seg := script.Segment{Tx: true}
	for _, tag := range tags {
		rel := tag + ".sql"
		b, err := os.ReadFile(filepath.Join(opts.Dir, rel))
		if err != nil {
			return source.Result{}, source.Errorf(rel, 0, "read: %v", err)
		}
		src.Files = append(src.Files, file(rel, b))
		if !slices.Contains(pending, tag) {
			continue
		}
		src.Pending = append(src.Pending, tag)
		text, line := string(b), 1
		for _, chunk := range strings.Split(text, breakpoint) {
			if bt := script.Parse(script.IssuerMigration, rel, tag, line, chunk); len(bt.Statements) > 0 {
				seg.Batches = append(seg.Batches, bt)
			}
			seg.Comments = append(seg.Comments, script.Comments(parse.ParseFile(rel, chunk), tag, line)...)
			line += strings.Count(chunk, "\n")
		}
	}
	var sc script.Script
	if len(src.Pending) > 0 {
		sc.Segments = []script.Segment{seg}
	}
	slices.SortFunc(src.Files, func(x, y source.File) int { return strings.Compare(x.Path, y.Path) })
	return source.Result{Script: sc, Source: src}, nil
}

// resolveVersions reads drizzle-orm (the migrator) from the flag or the
// nearest lockfile and drizzle-kit from the lockfile when it is there.
func resolveVersions(opts source.Options, src *source.Source) error {
	v, lock, err := npm.Version(opts.Dir, "drizzle-orm")
	if err != nil {
		return source.Errorf("", 0, "%v", err)
	}
	switch {
	case lock != nil && opts.ToolVersion != "" && opts.ToolVersion != v:
		return source.Errorf(lock.Rel, 0, "locks drizzle-orm %s but --tool-version is %s", v, opts.ToolVersion)
	case lock != nil:
		src.Files = append(src.Files, file(lock.Rel, lock.Data))
		src.ToolVersion, src.VersionSource = v, lock.Rel
	case opts.ToolVersion != "":
		src.ToolVersion, src.VersionSource = opts.ToolVersion, "flag"
	default:
		return source.Errorf("", 0, "no lockfile (package-lock.json, pnpm-lock.yaml, yarn.lock) locks drizzle-orm; declare its version with --tool-version (supported: 0.45)")
	}
	v = src.ToolVersion
	switch {
	case v == "1" || strings.HasPrefix(v, "1."):
		return source.Errorf("", 0, "drizzle-orm %s is Drizzle v1 (release candidate), which is not supported (supported: drizzle-orm 0.45 with drizzle-kit 0.31)", v)
	case strings.ContainsAny(v, "-+") || (v != "0.45" && !strings.HasPrefix(v, "0.45.")):
		return source.Errorf("", 0, "drizzle-orm %s is not supported (supported: 0.45 releases with drizzle-kit 0.31)", v)
	}
	kit, _, err := npm.Version(opts.Dir, "drizzle-kit")
	if err != nil {
		return source.Errorf("", 0, "%v", err)
	}
	if kit != "" {
		if !strings.HasPrefix(kit, "0.31.") || strings.ContainsAny(kit, "-+") {
			return source.Errorf("", 0, "drizzle-kit %s is not supported (supported: 0.31)", kit)
		}
		src.Config["drizzle-kit"] = kit
	}
	return nil
}

// resolveDriver reads the driver from package.json: exactly one PostgreSQL
// driver package, and it must be one the adapter supports.
func resolveDriver(dir string, src *source.Source) error {
	deps, pj, err := npm.Dependencies(dir)
	if err != nil {
		return source.Errorf("", 0, "%v", err)
	}
	if pj == nil {
		return source.Errorf("", 0, "no package.json at or above the migrations folder: the driver (pg or postgres) cannot be read")
	}
	src.Files = append(src.Files, file(pj.Rel, pj.Data))
	var found []string
	for pkg := range deps {
		if _, ok := drivers[pkg]; ok {
			found = append(found, pkg)
		}
	}
	slices.Sort(found)
	switch {
	case len(found) == 0:
		return source.Errorf(pj.Rel, 0, "no PostgreSQL driver in dependencies (supported: pg for node-postgres, postgres for postgres-js)")
	case len(found) > 1:
		return source.Errorf(pj.Rel, 0, "more than one database driver (%s): pgairlock cannot tell which one runs the migrations", strings.Join(found, ", "))
	case !slices.Contains(supported, drivers[found[0]]):
		return source.Errorf(pj.Rel, 0, "driver %s (%s) is not supported (supported: pg for node-postgres, postgres for postgres-js)", found[0], drivers[found[0]])
	}
	src.Driver = drivers[found[0]]
	return nil
}

// v1Layout reports a Drizzle v1 folder: subdirectories holding migration.sql.
func v1Layout(dir string) bool {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if _, err := os.Stat(filepath.Join(dir, e.Name(), "migration.sql")); e.IsDir() && err == nil {
			return true
		}
	}
	return false
}

func file(rel string, b []byte) source.File {
	sum := sha256.Sum256(b)
	return source.File{Path: rel, SHA256: hex.EncodeToString(sum[:])}
}
