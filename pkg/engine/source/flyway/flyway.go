// Package flyway reads Flyway 13.x (open source) SQL migrations and builds the
// execution script Flyway would run on PostgreSQL (migration sources spec,
// "Tool-specific rules → Flyway"; research section 1, flyway-13.13.0).
// Anything the adapter cannot establish exactly is a `*source.SemanticsError`
// naming the file and the reason; no proof is written.
//
// # Supported versions
//
// Flyway 13.x, open source. The version cannot be read from the migrations
// directory, so it must be declared with `--tool-version` (`13` or `13.<minor>…`);
// a missing or other version is refused. The behaviour was checked with Flyway
// 13.13.0.
//
// # Layout
//
// `--dir` is the Flyway project directory. The adapter reads:
//
//   - `flyway.conf` in `--dir`, when present. Keys read: `flyway.locations`,
//     `flyway.placeholders.*`, `flyway.placeholderPrefix`,
//     `flyway.placeholderSuffix`, `flyway.group`, `flyway.mixed`,
//     `flyway.executeInTransaction`, `flyway.postgresql.transactional.lock`,
//     `flyway.defaultSchema`, `flyway.schemas` and `flyway.table`.
//   - every location in `flyway.locations` (default: `--dir` itself),
//     recursively, for `*.sql` files named the default Flyway way:
//     `V<version>__<desc>.sql` (versioned), `U<version>__<desc>.sql` (undo)
//     and `R__<desc>.sql` (repeatable).
//   - `<script>.sql.conf` next to a script, with `executeInTransaction` only.
//
// Pending migrations are the versioned ones in version order (only those after
// `<version>` with `--pending after:<version>`), then every repeatable
// migration ordered by description. Undo scripts never run forward.
// Placeholders (`${name}`, case-insensitive) are replaced from
// `flyway.placeholders.*`; the built-in `${flyway:filename}` and
// `${flyway:table}` are supported, and `${flyway:defaultSchema}` when
// `flyway.defaultSchema` or `flyway.schemas` sets it.
//
// # Default schema
//
// With a default schema other than `public` (`flyway.defaultSchema`, else the
// first of `flyway.schemas`), Flyway puts that schema in front of the
// connection's search path before every migration, inside the migration's
// transaction. The adapter sends the same call as a tool-issued batch:
// `SELECT set_config('search_path', '"app","$user", public', false)`. It assumes
// the migration user's own search path is PostgreSQL's default.
//
//   - Schema-qualified names are planned as usual. Unqualified names are
//     taken to be in the default schema and measured there, but the plan does not
//     confirm it, so the proof is at best amber.
//   - The schema must exist in the lab template. Flyway would create a missing
//     one; pgairlock refuses the rehearsal.
//
// # Transactions
//
// Every statement is its own batch (Flyway executes each one separately over
// JDBC). A transactional migration is one transaction segment; a
// non-transactional one is a segment without a transaction; `group=true` makes
// the pending set one segment, without a transaction if any member is
// non-transactional.
//
// A migration is non-transactional when one of its statements matches
// Flyway's PostgreSQL list: `CREATE`/`DROP DATABASE`, `TABLESPACE` or
// `SUBSCRIPTION`, `ALTER SYSTEM`, `CREATE`/`DROP [UNIQUE] INDEX CONCURRENTLY`,
// `REINDEX SCHEMA`, `DATABASE` or `SYSTEM`, `VACUUM` and `DISCARD ALL`.
// `REINDEX … CONCURRENTLY` on an index or table and
// `DETACH PARTITION … CONCURRENTLY` are not on the list, so Flyway runs them in
// a transaction, where PostgreSQL rejects them. `executeInTransaction=false`
// (in `flyway.conf` or the script's `.sql.conf`) runs a migration without a
// transaction; a script's `.sql.conf` overrides the detection.
//
// With `postgresql.transactional.lock=true` (Flyway's default), Flyway holds
// an advisory lock in an open transaction on a second connection while a
// non-transactional migration runs. pgairlock does not reproduce that
// connection: it records the unreproduced fact
// `flyway.postgresql.transactional.lock`, so the proof is at best amber. It is
// red when the migration contains `CREATE INDEX CONCURRENTLY` or
// `REINDEX … CONCURRENTLY`, which wait for that transaction forever.
//
// # Refused
//
//   - `flyway.toml`, and any `.toml` config file.
//   - config keys that change how Flyway finds, names, parses or runs
//     migrations: `sqlMigrationPrefix`, `undoSqlMigrationPrefix`,
//     `repeatableSqlMigrationPrefix`, `sqlMigrationSeparator`,
//     `sqlMigrationSuffixes`, `placeholderSeparator`, `placeholderReplacement`,
//     `scriptPlaceholderPrefix`, `scriptPlaceholderSuffix`, `encoding`,
//     `outOfOrder`, `target`, `cherryPick`, `callbacks`, `skipDefaultCallbacks`,
//     `resolvers`, `skipDefaultResolvers`, `skipExecutingMigrations`, `initSql`
//     and `environment`; escapes, line continuations and `${…}` expansion in
//     the config file.
//   - locations that are not `filesystem:`, or not a plain directory inside
//     `--dir`.
//   - SQL files that are not versioned, undo or repeatable migrations
//     (callbacks and other SQL files), two migrations with the same version or
//     description, and script configuration keys other than
//     `executeInTransaction`.
//   - a file that is not valid UTF-8, a statement pgairlock cannot parse,
//     `COPY … FROM STDIN` with inline data, an unknown or unterminated
//     placeholder, a placeholder value that spans lines, and built-in
//     placeholders that depend on the live connection.
//   - a migration that mixes transactional and non-transactional statements
//     while `mixed=false` and neither its `.sql.conf` nor
//     `executeInTransaction=false` decides, and a group that mixes
//     transactional and non-transactional migrations while `mixed=false`
//     (Flyway rejects both).
package flyway

// The package comment above is the generated docs page for --from flyway
// (cmd/docsgen, sources/flyway.md): keep its sections true to the code.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/script"
	"github.com/pgairlock/pgairlock/pkg/engine/source"
)

// lockFactDetail explains the unreproduced fact recorded for a
// non-transactional migration under postgresql.transactional.lock=true.
const lockFactDetail = "Flyway holds pg_try_advisory_xact_lock in an open transaction on a second connection " +
	"while this migration runs without a transaction; pgairlock does not reproduce that connection " +
	"(statements that wait for older transactions, such as CREATE INDEX CONCURRENTLY, wait for it)"

// Adapter is the Flyway source adapter.
type Adapter struct{}

// Tool implements source.Adapter.
func (Adapter) Tool() string { return "flyway" }

type migration struct {
	kind    byte // 'V', 'U' or 'R'
	version version
	desc    string
	path    string // relative to Dir, slash-separated
	abs     string
	conf    *bool // executeInTransaction from <script>.sql.conf
}

func (m migration) id() string {
	if m.kind == 'R' {
		return "R:" + m.desc
	}
	return m.version.display
}

// Load implements source.Adapter.
func (a Adapter) Load(opts source.Options) (source.Result, error) {
	if err := checkVersion(opts.ToolVersion); err != nil {
		return source.Result{}, err
	}
	cfg, cfgFile, err := loadConfig(opts)
	if err != nil {
		return source.Result{}, err
	}
	src := source.Source{Tool: "flyway", ToolVersion: opts.ToolVersion, VersionSource: "flag", Config: cfg.record()}
	if cfgFile != "" {
		f, err := hashFile(opts.Dir, cfgFile)
		if err != nil {
			return source.Result{}, err
		}
		src.Files = append(src.Files, f)
	}
	migs, files, err := scan(opts.Dir, cfg.locations)
	if err != nil {
		return source.Result{}, err
	}
	src.Files = append(src.Files, files...)
	slices.SortFunc(src.Files, func(x, y source.File) int { return strings.Compare(x.Path, y.Path) })

	var pending []migration
	if opts.Pending.History {
		pending, err = cfg.selectHistory(migs, opts.Pending.Applied)
		src.Config["pending"] = "history"
		src.Config["history.table"] = source.HistoryTable{Schema: cfg.schema(), Table: cfg.table}.String()
	} else {
		pending, err = selectPending(migs, opts.Pending)
	}
	if err != nil {
		return source.Result{}, err
	}
	var segs []script.Segment
	for _, m := range pending {
		seg, err := cfg.segment(m)
		if err != nil {
			return source.Result{}, err
		}
		src.Pending = append(src.Pending, m.id())
		segs = append(segs, seg)
	}
	if cfg.group && len(segs) > 0 {
		g := script.Segment{Tx: segs[0].Tx}
		for i, seg := range segs {
			if i > 0 && !cfg.mixed && seg.Tx != g.Tx {
				m := pending[i]
				return source.Result{}, source.Errorf(m.path, 0, "Flyway rejects this group: detected both transactional and non-transactional "+
					"migrations within the same migration group (even though mixed is false); first offending migration %s", m.id())
			}
			g.Tx = g.Tx && seg.Tx
			g.Batches = append(g.Batches, seg.Batches...)
			g.Comments = append(g.Comments, seg.Comments...)
		}
		segs = []script.Segment{g}
	}
	if cfg.transactionalLock {
		for i, m := range pending {
			if (cfg.group && !segs[0].Tx) || (!cfg.group && !segs[i].Tx) {
				src.Facts = append(src.Facts, source.Fact{Kind: source.FactUnreproduced, Name: "flyway.postgresql.transactional.lock",
					Migration: m.id(), Path: m.path, Detail: lockFactDetail})
			}
		}
	}
	return source.Result{Script: script.Script{Segments: segs}, Source: src}, nil
}

func checkVersion(v string) error {
	if v == "" {
		return source.Errorf("", 0, "the Flyway version cannot be read from the migrations directory; declare it (supported: 13.x)")
	}
	if v != "13" && !strings.HasPrefix(v, "13.") {
		return source.Errorf("", 0, "Flyway %s is not supported (supported: 13.x)", v)
	}
	return nil
}

// segment builds the segment of one migration: the decision matrix of the
// spec, in Flyway's order (ParserSqlScript.java#L75-L104, #L182-L192).
func (c config) segment(m migration) (script.Segment, error) {
	raw, err := os.ReadFile(m.abs)
	if err != nil {
		return script.Segment{}, source.Errorf(m.path, 0, "read: %v", err)
	}
	if !utf8.Valid(raw) {
		return script.Segment{}, source.Errorf(m.path, 0, "not valid UTF-8 (only the default encoding is supported)")
	}
	text, err := c.substitute(m, string(raw))
	if err != nil {
		return script.Segment{}, err
	}
	f := parse.ParseFileIn(m.path, text, c.schema())
	var seg script.Segment
	hasTx, hasNonTx := false, false
	for _, s := range f.Statements {
		if s.Err != "" {
			return script.Segment{}, source.Errorf(m.path, s.Line, "pgairlock cannot parse this statement (%s), so it cannot tell how Flyway's parser splits the script", s.Err)
		}
		if simplifiedMatches(s.SQL, copyFromStdin) {
			return script.Segment{}, source.Errorf(m.path, s.Line, "COPY … FROM STDIN with an inline data block is not supported")
		}
		if nonTransactional(s.SQL) {
			hasNonTx = true
		} else {
			hasTx = true
		}
		if !c.mixed && hasTx && hasNonTx && m.conf == nil && c.executeInTransaction {
			return script.Segment{}, source.Errorf(m.path, s.Line, "Flyway rejects this script: detected both transactional and "+
				"non-transactional statements within the same migration (even though mixed is false)")
		}
		seg.Batches = append(seg.Batches, script.Batch{Issuer: script.IssuerMigration, SQL: s.SQL, Statements: []script.Statement{{
			Statement: s, Origin: script.Origin{Path: m.path, Line: s.Line, Migration: m.id()},
		}}})
	}
	if c.schema() != "public" && len(seg.Batches) > 0 {
		seg.Batches = slices.Insert(seg.Batches, 0, c.sessionSchema(m))
	}
	seg.Tx = !hasNonTx && c.executeInTransaction
	if m.conf != nil {
		seg.Tx = *m.conf
	}
	seg.Comments = script.Comments(f, m.id(), 1)
	return seg, nil
}

// substitute replaces placeholders as PlaceholderReplacingReader does
// (flyway-core/src/main/java/org/flywaydb/core/internal/parser/PlaceholderReplacingReader.java):
// names are case-insensitive, an unknown name is an error.
func (c config) substitute(m migration, text string) (string, error) {
	var b strings.Builder
	for {
		i := strings.Index(text, c.prefix)
		if i < 0 {
			b.WriteString(text)
			return b.String(), nil
		}
		line := strings.Count(b.String()+text[:i], "\n") + 1
		b.WriteString(text[:i])
		rest := text[i+len(c.prefix):]
		j := strings.Index(rest, c.suffix)
		if j < 0 {
			return "", source.Errorf(m.path, line, "unterminated placeholder %s", c.prefix)
		}
		name := rest[:j]
		v, ok := c.placeholders[strings.ToLower(name)]
		if !ok {
			v, ok, err := c.builtin(m, name)
			if err != nil {
				return "", source.Errorf(m.path, line, "%v", err)
			}
			if !ok {
				return "", source.Errorf(m.path, line, "no value provided for placeholder %s%s%s", c.prefix, name, c.suffix)
			}
			b.WriteString(v)
		} else {
			b.WriteString(v)
		}
		text = rest[j+len(c.suffix):]
	}
}

// builtin resolves Flyway's ${flyway:<name>} placeholders (ParsingContext.java)
// that do not depend on the live connection; the others fail closed.
func (c config) builtin(m migration, name string) (string, bool, error) {
	n, ok := strings.CutPrefix(strings.ToLower(name), "flyway:")
	if !ok {
		return "", false, nil
	}
	switch n {
	case "filename":
		return path.Base(m.path), true, nil
	case "table":
		return c.table, true, nil
	case "defaultschema":
		if c.defaultSchema != "" {
			return c.defaultSchema, true, nil
		}
		return "", false, fmt.Errorf("built-in placeholder %s%s%s comes from the connection's current schema; set flyway.defaultSchema or flyway.schemas", c.prefix, name, c.suffix)
	}
	return "", false, fmt.Errorf("built-in placeholder %s%s%s depends on the live connection or the run, which pgairlock does not reproduce", c.prefix, name, c.suffix)
}

// scan reads every location recursively and returns the migrations and the
// files read (scripts, undo scripts and script configs).
func scan(dir string, locations []string) ([]migration, []source.File, error) {
	var migs []migration
	var files []source.File
	seen := map[string]string{} // version or description key → path
	for _, loc := range locations {
		root := filepath.Join(dir, filepath.FromSlash(loc))
		var paths []string
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() && strings.HasSuffix(strings.ToLower(d.Name()), ".sql") {
				paths = append(paths, p)
			}
			return nil
		})
		if err != nil {
			return nil, nil, source.Errorf("", 0, "location %s: %v", loc, err)
		}
		slices.Sort(paths)
		for _, p := range paths {
			rel, _ := filepath.Rel(dir, p)
			rel = filepath.ToSlash(rel)
			m, err := parseName(rel)
			if err != nil {
				return nil, nil, err
			}
			m.abs = p
			key := string(m.kind) + m.version.key
			what := "version " + m.version.display
			if m.kind == 'R' {
				key, what = "R"+m.desc, "description "+m.desc
			}
			if other, dup := seen[key]; dup {
				return nil, nil, source.Errorf(rel, 0, "Flyway rejects this: found more than one migration with %s (also %s)", what, other)
			}
			seen[key] = rel
			f, err := hashFile(dir, p)
			if err != nil {
				return nil, nil, err
			}
			files = append(files, f)
			conf, err := os.ReadFile(p + ".conf")
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				// Only absence means no per-script configuration (review of #291).
				return nil, nil, source.Errorf(rel+".conf", 0, "cannot read the script configuration: %v", err)
			}
			if err == nil {
				if m.conf, err = scriptConf(rel+".conf", string(conf)); err != nil {
					return nil, nil, err
				}
				f, err := hashFile(dir, p+".conf")
				if err != nil {
					return nil, nil, err
				}
				files = append(files, f)
			}
			migs = append(migs, m)
		}
	}
	return migs, files, nil
}

// parseName applies Flyway's default naming (ResourceNameParser.java):
// V<version>__<desc>.sql, U<version>__<desc>.sql, R__<desc>.sql.
func parseName(rel string) (migration, error) {
	name := path.Base(rel)
	base := name[:len(name)-len(".sql")]
	m := migration{path: rel}
	if base != "" {
		m.kind = base[0]
	}
	left, desc, ok := strings.Cut(base[min(1, len(base)):], "__")
	switch {
	case !ok || (m.kind != 'V' && m.kind != 'U' && m.kind != 'R'):
		return m, source.Errorf(rel, 0, "not a versioned, undo or repeatable migration (V<version>__<desc>.sql, U…, R__<desc>.sql); callbacks and other SQL files are not supported")
	case m.kind == 'R' && left != "":
		return m, source.Errorf(rel, 0, "a repeatable migration cannot contain a version")
	case m.kind != 'R':
		v, err := parseVersion(left)
		if err != nil {
			return m, source.Errorf(rel, 0, "%v", err)
		}
		m.version = v
	}
	m.desc = strings.ReplaceAll(desc, "_", " ")
	return m, nil
}

// selectPending returns the versioned migrations in version order (after
// p.After, when set) followed by every repeatable migration ordered by
// description (ResolvedMigrationComparator.java). Undo scripts never run forward.
func selectPending(migs []migration, p source.Pending) ([]migration, error) {
	var after *version
	if p.After != "" {
		v, err := parseVersion(p.After)
		if err != nil {
			return nil, source.Errorf("", 0, "pending after:%s: %v", p.After, err)
		}
		after = &v
	}
	var versioned, repeatable []migration
	for _, m := range migs {
		switch {
		case m.kind == 'V' && (after == nil || m.version.compare(*after) > 0):
			versioned = append(versioned, m)
		case m.kind == 'R':
			repeatable = append(repeatable, m)
		}
	}
	slices.SortStableFunc(versioned, func(x, y migration) int { return x.version.compare(y.version) })
	slices.SortStableFunc(repeatable, func(x, y migration) int { return strings.Compare(x.desc, y.desc) })
	return append(versioned, repeatable...), nil
}

func hashFile(dir, p string) (source.File, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return source.File{}, source.Errorf("", 0, "read %s: %v", p, err)
	}
	rel, err := filepath.Rel(dir, p)
	if err != nil {
		rel = p
	}
	sum := sha256.Sum256(b)
	return source.File{Path: filepath.ToSlash(rel), SHA256: hex.EncodeToString(sum[:])}, nil
}
