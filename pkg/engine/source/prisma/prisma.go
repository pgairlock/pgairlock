// Package prisma reads Prisma Migrate 7.0 to 7.10 migrations
// (prisma/migrations/<dir>/migration.sql and migration_lock.toml) and builds
// the execution script `prisma migrate deploy` runs on PostgreSQL (migration
// sources spec, "Tool-specific rules → Prisma"; research section 2A).
// Anything the adapter cannot establish exactly is a `*source.SemanticsError`
// naming the file and the reason; no proof is written.
//
// # Supported versions
//
// Prisma 7.0 to 7.10 releases. The version comes from the nearest lockfile at
// or above `--dir` that locks `prisma` (`package-lock.json`, `pnpm-lock.yaml`
// or `yarn.lock`, searched up to the repository root), or from
// `--tool-version` when no lockfile locks it. A `--tool-version` that differs
// from the locked version is refused. The behaviour was checked with Prisma
// 7.3.0, 7.4.0 and 7.10.1.
//
// # Layout
//
// `--dir` is the migrations directory (usually `prisma/migrations`). It holds
// `migration_lock.toml` with `provider = "postgresql"` and one directory per
// migration with its `migration.sql`. Migrations run in directory-name order.
// `--pending after:<dir>` selects the migrations after that directory; the
// default is all of them.
//
// `--pending history` reads `public._prisma_migrations` and selects as
// `prisma migrate deploy` does: every directory without a row that is not
// rolled back, also one older than the last applied migration.
//
// # Transactions
//
// Prisma sends no BEGIN. From 7.4.0 the schema engine splits a file with the
// sqlparser crate and sends each statement as its own simple query, so each
// one autocommits (prisma-engines PR #5767); before 7.4.0, and whenever
// sqlparser fails, the whole file is one simple query, one implicit
// transaction, so `CREATE INDEX CONCURRENTLY` fails there unless it is alone in
// the file.
//
// pgairlock cannot run sqlparser, so from 7.4.0 a file is accepted only inside
// a support boundary where both parsers agree: no dollar-quoted string, psql
// meta-command, `DO` or `COPY` statement, `CREATE FUNCTION`, `PROCEDURE` or
// `TRIGGER` body, and no statement pgairlock's parser rejects. For a file
// outside it, `--prisma-parse=split` or `--prisma-parse=whole` declares how
// Prisma's parser treats it; the declaration is recorded as a declared fact,
// so the proof is at best amber.
//
// # Refused
//
//   - Prisma 8 (a different migration system), pre-releases, and any version
//     outside 7.0 to 7.10, or one without a minor version.
//   - no lockfile that locks `prisma` and no `--tool-version`.
//   - a missing `migration_lock.toml`, or a provider other than `postgresql`.
//   - a migration directory without `migration.sql` (the Prisma 8 layout).
//   - directory names with characters other than lowercase ASCII letters,
//     digits and `_`, and adjacent names that do not first differ in a digit:
//     Prisma orders directories with JavaScript's localeCompare, which
//     pgairlock does not reproduce.
//   - a `migration.sql` that is not valid UTF-8.
//   - from 7.4.0, a file outside the support boundary without
//     `--prisma-parse`, and a declared split of a statement pgairlock cannot
//     parse.
//   - with `--pending history`: a failed migration that is not resolved
//     (P3009), tables in the database but no `_prisma_migrations` (P3005), and
//     a `_prisma_migrations` table in another schema.
package prisma

// The package comment above is the generated docs page for --from prisma
// (cmd/docsgen, sources/prisma.md): keep its sections true to the code.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/script"
	"github.com/pgairlock/pgairlock/pkg/engine/source"
	"github.com/pgairlock/pgairlock/pkg/engine/source/npm"
)

// Adapter is the Prisma Migrate source adapter.
type Adapter struct{}

// Tool implements source.Adapter.
func (Adapter) Tool() string { return "prisma" }

const lockFile = "migration_lock.toml"

// Load implements source.Adapter. opts.Dir is the migrations directory.
func (Adapter) Load(opts source.Options) (source.Result, error) {
	src := source.Source{Tool: "prisma", Config: map[string]string{}}
	minor, err := resolveVersion(opts, &src)
	if err != nil {
		return source.Result{}, err
	}
	split := minor >= 4
	src.Config["statements"] = "one call per file"
	if split {
		src.Config["statements"] = "one call per statement"
	}
	if opts.PrismaParse != "" {
		src.Config["prisma-parse"] = string(opts.PrismaParse)
	}
	lock, err := readLock(opts.Dir)
	if err != nil {
		return source.Result{}, err
	}
	src.Files = append(src.Files, lock)
	dirs, err := migrationDirs(opts.Dir)
	if err != nil {
		return source.Result{}, err
	}
	pending := dirs
	if a := opts.Pending.After; a != "" {
		i := slices.Index(dirs, a)
		if i < 0 {
			return source.Result{}, source.Errorf("", 0, "pending after:%s: no migration directory with that name", a)
		}
		pending = dirs[i+1:]
	}
	if opts.Pending.History {
		if pending, err = selectHistory(dirs, opts.Pending.Applied); err != nil {
			return source.Result{}, err
		}
		src.Config["pending"], src.Config["history.table"] = "history", opts.Pending.Applied.Table.String()
	}
	var segs []script.Segment
	for _, d := range dirs {
		rel := d + "/migration.sql"
		raw, err := os.ReadFile(filepath.Join(opts.Dir, d, "migration.sql"))
		if err != nil {
			return source.Result{}, source.Errorf(d, 0, "read migration.sql: %v (a Prisma 7 migration directory holds migration.sql; the Prisma 8 layout is not supported)", err)
		}
		sum := sha256.Sum256(raw)
		src.Files = append(src.Files, source.File{Path: rel, SHA256: hex.EncodeToString(sum[:])})
		if !slices.Contains(pending, d) {
			continue
		}
		seg, fact, err := segment(d, rel, raw, split, opts.PrismaParse)
		if err != nil {
			return source.Result{}, err
		}
		if fact != nil {
			src.Facts = append(src.Facts, *fact)
		}
		seg.Comments = script.Comments(parse.ParseFile(rel, string(raw)), d, 1)
		src.Pending = append(src.Pending, d)
		segs = append(segs, seg)
	}
	if opts.PrismaParse != "" && len(src.Facts) == 0 { // any declaration caps the verdict (M-AC6b)
		src.Facts = append(src.Facts, source.Fact{Kind: source.FactDeclared, Name: "prisma.parse",
			Detail: "declared --prisma-parse=" + string(opts.PrismaParse) + "; no pending file needed it"})
	}
	slices.SortFunc(src.Files, func(x, y source.File) int { return strings.Compare(x.Path, y.Path) })
	return source.Result{Script: script.Script{Segments: segs}, Source: src}, nil
}

// segment builds the autocommit segment of one migration: one call per
// statement (split) or one call for the whole file.
func segment(id, rel string, raw []byte, split bool, declared source.PrismaParse) (script.Segment, *source.Fact, error) {
	if !utf8.Valid(raw) {
		return script.Segment{}, nil, source.Errorf(rel, 0, "not valid UTF-8")
	}
	text := string(raw)
	var fact *source.Fact
	if split {
		f := parse.ParseFile(rel, text)
		what, line := outsideBoundary(text, f)
		if what != "" {
			switch declared {
			case "":
				return script.Segment{}, nil, source.Errorf(rel, line, "%s: Prisma's SQL parser (sqlparser) may fail on this file and then send it "+
					"as one call (one implicit transaction); pgairlock cannot run that parser. Declare the outcome with --prisma-parse=split|whole", what)
			case source.PrismaParseSplit:
				fact = &source.Fact{Detail: fmt.Sprintf("declared --prisma-parse=split: Prisma's parser splits this file (%s at line %d) into one call per statement", what, line)}
			case source.PrismaParseWhole:
				fact = &source.Fact{Detail: fmt.Sprintf("declared --prisma-parse=whole: Prisma's parser fails on this file (%s at line %d) and sends it as one call", what, line)}
				split = false
			}
			fact.Kind, fact.Name, fact.Migration, fact.Path = source.FactDeclared, "prisma.parse", id, rel
		}
		if split {
			var seg script.Segment
			for _, s := range f.Statements {
				if s.Err != "" { // a declared split still needs pgairlock to find the statements
					return script.Segment{}, nil, source.Errorf(rel, s.Line, "pgairlock cannot parse this statement (%s), so it cannot split the file", s.Err)
				}
				seg.Batches = append(seg.Batches, script.Batch{Issuer: script.IssuerMigration, SQL: s.SQL, Statements: []script.Statement{{
					Statement: s, Origin: script.Origin{Path: rel, Line: s.Line, Migration: id},
				}}})
			}
			return seg, fact, nil
		}
	}
	var seg script.Segment
	if b := script.Parse(script.IssuerMigration, rel, id, 1, text); len(b.Statements) > 0 {
		seg.Batches = []script.Batch{b}
	}
	return seg, fact, nil
}

// outsideBoundary returns the first construct of the spec's support boundary
// that the file contains, and its line: a dollar-quoted string, a psql
// meta-command, DO, a CREATE FUNCTION/PROCEDURE/TRIGGER body, COPY, or a
// statement pgairlock's parser rejects.
func outsideBoundary(text string, f parse.File) (string, int) {
	if what, line := lexical(text); what != "" {
		return what, line
	}
	for _, s := range f.Statements {
		w := leadingWords(s.SQL, 5)
		if len(w) > 2 && w[0] == "CREATE" && w[1] == "OR" && w[2] == "REPLACE" {
			w = append([]string{"CREATE"}, w[3:]...)
		}
		if len(w) > 1 && w[0] == "CREATE" && (w[1] == "CONSTRAINT" || w[1] == "EVENT") {
			w = append([]string{"CREATE"}, w[2:]...)
		}
		switch {
		case len(w) > 0 && (w[0] == "DO" || w[0] == "COPY"):
			return w[0] + " statement", s.Line
		case len(w) > 1 && w[0] == "CREATE" && (w[1] == "FUNCTION" || w[1] == "PROCEDURE" || w[1] == "TRIGGER"):
			return "CREATE " + w[1] + " body", s.Line
		}
	}
	for _, s := range f.Statements {
		if s.Err != "" {
			return "a statement pgairlock cannot parse (" + s.Err + ")", s.Line
		}
	}
	return "", 0
}

// lexical finds a dollar-quoted string or a psql meta-command (a line whose
// first non-blank character is a backslash), skipping comments, string
// literals and quoted identifiers.
func lexical(text string) (string, int) {
	line, lineStart := 1, true
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case c == '\n':
			line, lineStart = line+1, true
			continue
		case c == ' ' || c == '\t' || c == '\r':
			continue
		case c == '\\' && lineStart:
			return "psql meta-command", line
		}
		lineStart = false
		switch {
		case c == '-' && strings.HasPrefix(text[i:], "--"):
			j := strings.IndexByte(text[i:], '\n')
			if j < 0 {
				return "", 0
			}
			i += j - 1
		case c == '/' && strings.HasPrefix(text[i:], "/*"):
			depth, j := 0, i
			for j < len(text) {
				if strings.HasPrefix(text[j:], "/*") {
					depth, j = depth+1, j+2
				} else if strings.HasPrefix(text[j:], "*/") {
					depth, j = depth-1, j+2
					if depth == 0 {
						break
					}
				} else {
					j++
				}
			}
			line += strings.Count(text[i:j], "\n")
			i = j - 1
		case c == '\'' || c == '"':
			// An escape string E'…' (the E is the previous one-letter word) treats a
			// backslash as escaping the next byte, so \' does not end it (review of #301).
			escape := c == '\'' && i > 0 && (text[i-1] == 'E' || text[i-1] == 'e') && (i == 1 || !isIdent(text[i-2]))
			j := i + 1
			for j < len(text) {
				if escape && text[j] == '\\' {
					j += 2
					continue
				}
				if text[j] == c && j+1 < len(text) && text[j+1] == c {
					j += 2
					continue
				}
				if text[j] == c {
					break
				}
				j++
			}
			line += strings.Count(text[i:min(j, len(text))], "\n")
			i = j
		case c == '$' && (i == 0 || !isIdent(text[i-1])):
			j := i + 1
			for j < len(text) && isIdent(text[j]) && !(j == i+1 && text[j] >= '0' && text[j] <= '9') {
				j++
			}
			if j < len(text) && text[j] == '$' {
				return "dollar-quoted string", line
			}
		case isIdent(c): // a whole word, so a '$' inside an identifier (a$b) is not a quote
			for i+1 < len(text) && (isIdent(text[i+1]) || text[i+1] == '$') {
				i++
			}
		}
	}
	return "", 0
}

func isIdent(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

// leadingWords returns up to n leading keywords of sql, upper-cased, after
// comments and blanks.
func leadingWords(sql string, n int) []string {
	var out []string
	for i := 0; i < len(sql) && len(out) < n; {
		switch c := sql[i]; {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			i++
		case strings.HasPrefix(sql[i:], "--"):
			j := strings.IndexByte(sql[i:], '\n')
			if j < 0 {
				return out
			}
			i += j
		case strings.HasPrefix(sql[i:], "/*"):
			j := strings.Index(sql[i:], "*/")
			if j < 0 {
				return out
			}
			i += j + 2
		case isIdent(c):
			j := i
			for j < len(sql) && isIdent(sql[j]) {
				j++
			}
			out = append(out, strings.ToUpper(sql[i:j]))
			i = j
		default:
			return out
		}
	}
	return out
}

// resolveVersion takes the version from the nearest lockfile or the flag and
// checks it is 7.0 to 7.10; it returns the minor version.
func resolveVersion(opts source.Options, src *source.Source) (int, error) {
	v, lock, err := npm.Version(opts.Dir, "prisma")
	if err != nil {
		return 0, source.Errorf("", 0, "%v", err)
	}
	switch {
	case lock != nil && opts.ToolVersion != "" && opts.ToolVersion != v:
		return 0, source.Errorf(lock.Rel, 0, "locks prisma %s but --tool-version is %s", v, opts.ToolVersion)
	case lock != nil:
		sum := sha256.Sum256(lock.Data)
		src.Files = append(src.Files, source.File{Path: lock.Rel, SHA256: hex.EncodeToString(sum[:])})
		src.ToolVersion, src.VersionSource = v, lock.Rel
	case opts.ToolVersion != "":
		src.ToolVersion, src.VersionSource = opts.ToolVersion, "flag"
	default:
		return 0, source.Errorf("", 0, "no lockfile (package-lock.json, pnpm-lock.yaml, yarn.lock) locks prisma; declare the version with --tool-version (supported: 7.0 to 7.10)")
	}
	v = src.ToolVersion
	if strings.HasPrefix(v, "8.") || v == "8" {
		return 0, source.Errorf("", 0, "Prisma 8 (%s) replaces Prisma Migrate with a different migration system and is not supported (supported: 7.0 to 7.10)", v)
	}
	if strings.ContainsAny(v, "-+") {
		return 0, source.Errorf("", 0, "Prisma %s is a pre-release; only releases 7.0 to 7.10 are supported", v)
	}
	parts := strings.Split(v, ".")
	if len(parts) < 2 {
		return 0, source.Errorf("", 0, "Prisma version %s needs a minor version: semantics change at 7.4.0", v)
	}
	major, err1 := strconv.Atoi(parts[0])
	minor, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || major != 7 || minor > 10 || len(parts) > 3 {
		return 0, source.Errorf("", 0, "Prisma %s is not supported (supported: 7.0 to 7.10)", v)
	}
	return minor, nil
}

// readLock checks migration_lock.toml: the provider must be postgresql.
func readLock(dir string) (source.File, error) {
	b, err := os.ReadFile(filepath.Join(dir, lockFile))
	if errors.Is(err, fs.ErrNotExist) {
		return source.File{}, source.Errorf(lockFile, 0, "missing: Prisma writes it next to the migration directories; is --dir the migrations directory?")
	}
	if err != nil {
		return source.File{}, source.Errorf(lockFile, 0, "read: %v", err)
	}
	provider := ""
	for _, l := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(l, "="); ok && strings.TrimSpace(k) == "provider" {
			provider = strings.Trim(strings.TrimSpace(v), "\"'")
		}
	}
	if provider != "postgresql" {
		return source.File{}, source.Errorf(lockFile, 0, "provider %q: only postgresql is supported", provider)
	}
	sum := sha256.Sum256(b)
	return source.File{Path: lockFile, SHA256: hex.EncodeToString(sum[:])}, nil
}

// migrationDirs lists the migration directories in Prisma's order. Prisma
// sorts names with JavaScript's localeCompare (ICU collation in the process
// locale; prisma/packages/migrate/src/utils/listMigrations.ts), which differs
// from byte order ("_" sorts before digits) and between locales. The adapter
// accepts names of lowercase ASCII letters, digits and "_" only when every
// adjacent pair first differs in a digit, where all locales agree with byte
// order; anything else is rejected rather than guessed.
func migrationDirs(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, source.Errorf("", 0, "read the migrations directory: %v", err)
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		n := e.Name()
		for _, c := range []byte(n) {
			if !(c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z') {
				return nil, source.Errorf(n, 0, "the name has %q: only lowercase ASCII letters, digits and _ are accepted, "+
					"because Prisma orders directories with localeCompare and pgairlock does not reproduce locale collation", c)
			}
		}
		names = append(names, n)
	}
	slices.Sort(names)
	for i := 1; i < len(names); i++ {
		a, b := names[i-1], names[i]
		k := 0
		for k < len(a) && k < len(b) && a[k] == b[k] {
			k++
		}
		if k == len(a) || !isDigit(a[k]) || !isDigit(b[k]) {
			return nil, source.Errorf(a, 0, "the order of %s and %s under Prisma's localeCompare depends on the locale "+
				"or differs from byte order; names must first differ in a digit (Prisma's timestamp prefix)", a, b)
		}
	}
	return names, nil
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }
