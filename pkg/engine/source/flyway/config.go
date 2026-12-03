package flyway

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/script"
	"github.com/pgairlock/pgairlock/pkg/engine/source"
)

// config is the resolved Flyway configuration that affects semantics.
// historyKeys change how Flyway validates the history table before migrating
// (ignore patterns, validation, baselining). They are not modelled, so with
// --pending history they are refused instead of assuming the defaults
// (review of #305).
var historyKeys = map[string]bool{
	"ignoreMigrationPatterns": true, "validateOnMigrate": true, "validateMigrationNaming": true,
	"baselineOnMigrate": true, "baselineVersion": true, "baselineDescription": true,
	"ignoreMissingMigrations": true, "ignoreIgnoredMigrations": true, "ignorePendingMigrations": true,
	"ignoreFutureMigrations": true, "cleanOnValidationError": true,
}

type config struct {
	historySetting       error    // the first history-validation key set, refused with --pending history
	locations            []string // slash-separated, relative to Dir
	placeholders         map[string]string
	rawPlaceholders      map[string]string // as written, for the record
	prefix, suffix       string
	group, mixed         bool
	executeInTransaction bool
	transactionalLock    bool
	defaultSchema        string
	table                string
}

// unsupportedKeys change how Flyway finds, names, parses or runs migrations
// in ways this adapter does not model; their presence fails closed.
var unsupportedKeys = map[string]bool{
	"sqlMigrationPrefix": true, "undoSqlMigrationPrefix": true, "repeatableSqlMigrationPrefix": true,
	"sqlMigrationSeparator": true, "sqlMigrationSuffixes": true, "placeholderSeparator": true,
	"placeholderReplacement": true, "scriptPlaceholderPrefix": true, "scriptPlaceholderSuffix": true,
	"encoding": true, "outOfOrder": true, "target": true, "cherryPick": true, "callbacks": true,
	"skipDefaultCallbacks": true, "resolvers": true, "skipDefaultResolvers": true,
	"skipExecutingMigrations": true, "initSql": true, "environment": true,
}

// loadConfig reads opts.ConfigFile, or flyway.conf in Dir. TOML is rejected:
// parsing it needs a dependency the spec does not list yet.
func loadConfig(opts source.Options) (config, string, error) {
	c := config{locations: []string{"."}, placeholders: map[string]string{}, rawPlaceholders: map[string]string{},
		prefix: "${", suffix: "}", executeInTransaction: true, transactionalLock: true, table: "flyway_schema_history"}
	file := opts.ConfigFile
	if file == "" {
		if _, err := os.Stat(filepath.Join(opts.Dir, "flyway.toml")); err == nil {
			return c, "", source.Errorf("flyway.toml", 0, "TOML configuration is not supported yet; use flyway.conf")
		}
		file = filepath.Join(opts.Dir, "flyway.conf")
		if _, err := os.Stat(file); err != nil {
			return c, "", nil
		}
	}
	rel := relTo(opts.Dir, file)
	if strings.HasSuffix(strings.ToLower(file), ".toml") {
		return c, "", source.Errorf(rel, 0, "TOML configuration is not supported yet; use flyway.conf")
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return c, "", source.Errorf(rel, 0, "read: %v", err)
	}
	var schemas string
	var schemasErr error // set when flyway.schemas is configured
	for n, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' || line[0] == '!' {
			continue
		}
		if strings.Contains(line, `\`) || strings.Contains(line, "${") {
			return c, "", source.Errorf(rel, n+1, "escapes, line continuations and ${…} expansion in the config file are not supported")
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return c, "", source.Errorf(rel, n+1, "want key=value")
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		key, ok := strings.CutPrefix(k, "flyway.")
		if !ok {
			continue
		}
		bad := func(format string, a ...any) error {
			return source.Errorf(rel, n+1, "%s: "+format, append([]any{k}, a...)...)
		}
		switch {
		case unsupportedKeys[key]:
			return c, "", bad("not supported by the pgairlock Flyway adapter")
		case historyKeys[key]:
			if c.historySetting == nil {
				c.historySetting = bad("changes Flyway's history validation, which pgairlock does not model; --pending history is refused with it")
			}
		case strings.HasPrefix(key, "placeholders."):
			name := strings.TrimPrefix(key, "placeholders.")
			c.placeholders[strings.ToLower(name)] = v
			c.rawPlaceholders[name] = v
		case key == "locations":
			c.locations = nil
			for _, l := range strings.Split(v, ",") {
				p, ok := strings.CutPrefix(strings.TrimSpace(l), "filesystem:")
				clean := path.Clean(filepath.ToSlash(p))
				switch {
				case !ok:
					return c, "", bad("only filesystem: locations are supported, got %q", l)
				case strings.ContainsAny(p, "*?") || path.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, "../"):
					return c, "", bad("location %q must be a plain directory inside the migrations directory", l)
				}
				c.locations = append(c.locations, clean)
			}
		case key == "placeholderPrefix":
			c.prefix = v
		case key == "placeholderSuffix":
			c.suffix = v
		case key == "group", key == "mixed", key == "executeInTransaction", key == "postgresql.transactional.lock":
			lv := strings.ToLower(v)
			if lv != "true" && lv != "false" {
				return c, "", bad("want true or false, got %q", v)
			}
			flags := map[string]*bool{"group": &c.group, "mixed": &c.mixed, "executeInTransaction": &c.executeInTransaction,
				"postgresql.transactional.lock": &c.transactionalLock}
			*flags[key] = lv == "true"
		case key == "defaultSchema":
			c.defaultSchema = v
		case key == "schemas":
			schemas = v
			schemasErr = bad("lists a schema other than the default schema; Flyway's preflight checks it and pgairlock does not model that, so --pending history is refused with it")
			if strings.Contains(v, ",") && c.historySetting == nil {
				// Flyway's preflight checks every listed schema for a history table and
				// emptiness; only one is modelled (review of #305).
				schemasErr = bad("several schemas are not modelled; --pending history is refused with them")
			}
		case key == "table":
			c.table = v
		}
	}
	if c.prefix == "" || c.suffix == "" {
		return c, "", source.Errorf(rel, 0, "empty placeholder prefix or suffix")
	}
	// Review of #305: Flyway checks every configured schema; only the default
	// schema is read, so a schemas list that is not exactly it is refused for history.
	if schemas != "" && c.historySetting == nil {
		def := c.defaultSchema
		if def == "" {
			def = strings.TrimSpace(strings.Split(schemas, ",")[0])
		}
		if strings.Contains(schemas, ",") || strings.TrimSpace(schemas) != def {
			c.historySetting = schemasErr
		}
	}
	if c.defaultSchema == "" && schemas != "" { // ParsingContext.populate: defaultSchema, else schemas[0]
		c.defaultSchema = strings.TrimSpace(strings.Split(schemas, ",")[0])
	}
	for name, v := range c.placeholders {
		if strings.Contains(v, "\n") {
			return c, "", source.Errorf(rel, 0, "placeholder %s spans lines; statement origins would shift", name)
		}
	}
	return c, file, nil
}

// schema is the default schema, where the history table and unqualified names live.
func (c config) schema() string {
	if c.defaultSchema == "" {
		return "public"
	}
	return c.defaultSchema
}

// sessionSchema is the batch Flyway 13.13.0 sends on the migration connection
// before each migration (DbMigrate.doMigrateGroup,
// PostgreSQLConnection.changeCurrentSchemaTo): the default schema in front of
// the search path the connection started with, taken here as PostgreSQL's
// default. The plan reads it as the SET search_path it is.
func (c config) sessionSchema(m migration) script.Batch {
	path := `"` + strings.ReplaceAll(c.schema(), `"`, `""`) + `","$user", public`
	b := script.Parse(script.IssuerTool, "", m.id(), 1, "SELECT set_config('search_path', '"+strings.ReplaceAll(path, "'", "''")+"', false)")
	b.Statements[0].Kind, b.Statements[0].Set = parse.KindSet, &parse.Set{Name: "search_path", Value: path}
	return b
}

// record is the resolved configuration written to the source metadata.
func (c config) record() map[string]string {
	locs := make([]string, len(c.locations))
	for i, l := range c.locations {
		locs[i] = "filesystem:" + l
	}
	m := map[string]string{
		"locations":                     strings.Join(locs, ","),
		"group":                         strconv.FormatBool(c.group),
		"mixed":                         strconv.FormatBool(c.mixed),
		"executeInTransaction":          strconv.FormatBool(c.executeInTransaction),
		"postgresql.transactional.lock": strconv.FormatBool(c.transactionalLock),
		"placeholderPrefix":             c.prefix,
		"placeholderSuffix":             c.suffix,
		"table":                         c.table,
	}
	if c.defaultSchema != "" {
		m["defaultSchema"] = c.defaultSchema
	}
	for k, v := range c.rawPlaceholders {
		m["placeholders."+k] = v
	}
	return m
}

// scriptConf reads <script>.sql.conf (SqlScriptMetadata.java#L38-L56). Only
// executeInTransaction is supported; Flyway itself rejects unknown keys.
func scriptConf(rel, text string) (*bool, error) {
	var exec *bool
	for n, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' || line[0] == '!' {
			continue
		}
		k, v, _ := strings.Cut(line, "=")
		k, v = strings.TrimSpace(k), strings.ToLower(strings.TrimSpace(v))
		if k != "executeInTransaction" {
			return nil, source.Errorf(rel, n+1, "script configuration %s is not supported", k)
		}
		if v != "true" && v != "false" {
			return nil, source.Errorf(rel, n+1, "executeInTransaction: want true or false, got %q", v)
		}
		b := v == "true"
		exec = &b
	}
	return exec, nil
}

func relTo(dir, p string) string {
	if r, err := filepath.Rel(dir, p); err == nil {
		return filepath.ToSlash(r)
	}
	return filepath.ToSlash(p)
}

// version is a Flyway migration version (MigrationVersion.java): '_' reads
// as '.', parts compare numerically, trailing zero parts are dropped.
type version struct {
	display string
	parts   []string // decimal, without leading zeros
	key     string
}

func parseVersion(s string) (version, error) {
	norm := strings.ReplaceAll(s, "_", ".")
	v := version{display: norm}
	for _, p := range strings.Split(norm, ".") {
		if p == "" || strings.Trim(p, "0123456789") != "" {
			return v, fmt.Errorf("could not recognise version number %q", s)
		}
		p = strings.TrimLeft(p, "0")
		if p == "" {
			p = "0"
		}
		v.parts = append(v.parts, p)
	}
	for len(v.parts) > 1 && v.parts[len(v.parts)-1] == "0" {
		v.parts = v.parts[:len(v.parts)-1]
	}
	v.key = strings.Join(v.parts, ".")
	return v, nil
}

func (v version) compare(o version) int {
	for i := 0; i < max(len(v.parts), len(o.parts)); i++ {
		a, b := "0", "0"
		if i < len(v.parts) {
			a = v.parts[i]
		}
		if i < len(o.parts) {
			b = o.parts[i]
		}
		if len(a) != len(b) {
			return len(a) - len(b)
		}
		if c := strings.Compare(a, b); c != 0 {
			return c
		}
	}
	return 0
}
