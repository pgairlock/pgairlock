package pga012

import (
	"regexp"
	"slices"
	"strings"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
)

// target matches the table of a CREATE TABLE or ALTER TABLE … ADD written
// without a schema. The parsed statement only says that some relation of it is
// unqualified, possibly just the referenced one.
var target = regexp.MustCompile(`(?i)^(?:CREATE\s+(?:UNLOGGED\s+)?TABLE|ALTER\s+TABLE(?:\s+ONLY)?)\s+("[^"]+"|[a-z_][a-z0-9_$]*)(?:\s*\(|\s+ADD\s)`)

// unqualified reports that s names its table without a schema.
func unqualified(s plan.Statement) bool {
	m := target.FindStringSubmatch(s.SQL)
	if m == nil || strings.HasPrefix(s.Table, "public.pg_") { // pg_catalog is searched before the path
		return false
	}
	name := strings.Trim(m[1], `"`)
	if name == m[1] {
		name = strings.ToLower(name)
	}
	return s.Table == "public."+name
}

// onNewTable returns the statements (by N) that alter a table created earlier
// in the same file, both times by the same unqualified name. CREATE TABLE
// creates in the first schema of the search_path and ALTER TABLE looks there
// first, so the path itself need not be known, only that it did not change.
func onNewTable(p plan.Plan) map[int]bool {
	out, created := map[int]bool{}, map[string]bool{}
	for i, s := range p.Statements {
		// SET LOCAL ends with its transaction, and each file stands alone.
		if s.TxBoundary || (i > 0 && s.File != p.Statements[i-1].File) {
			clear(created)
		}
		out[s.N] = s.Kind == parse.KindAlterTable && created[s.Table] && unqualified(s)
		if !keepsNames(s) {
			clear(created)
		}
		switch {
		case s.Kind == parse.KindCreateTable && !s.Create.IfNotExists && s.Create.Unsupported == "" && unqualified(s):
			created[s.Table] = true
		case s.Kind == parse.KindDrop: // of any schema
			for _, n := range s.Drop.Names {
				delete(created, "public."+n[strings.LastIndex(n, ".")+1:])
			}
		}
	}
	return out
}

// keepsNames reports that s cannot change what an unqualified table name means
// or fill a new table. It lists what is known to be safe: a statement that may
// run a function the rule cannot read, and everything else, is not.
func keepsNames(s plan.Statement) bool {
	switch s.Kind {
	case parse.KindCreateTable:
		return !s.Create.Temp // pg_temp is searched first
	case parse.KindIndex:
		return strings.Count(s.SQL, "(") == 1 // only the column list: no expression
	case parse.KindAlterTable:
		return !slices.ContainsFunc(s.Alter, func(c parse.AlterCmd) bool {
			return c.Op != parse.AddForeignKey && c.Op != parse.AddUnique && (c.Op != parse.AddColumn || c.HasDefault && !c.DefaultConst)
		})
	case parse.KindRename:
		return s.Rename.Object == "column" || s.Rename.Object == "constraint" || s.Rename.Object == "index"
	case parse.KindDrop:
		return s.Drop.Object == "table" || s.Drop.Object == "index"
	case parse.KindSet:
		return !slices.Contains([]string{"search_path", "all", "role", "session_authorization"}, strings.ToLower(s.Set.Name))
	case parse.KindTransaction:
		return s.Txn == "begin"
	}
	return false
}
