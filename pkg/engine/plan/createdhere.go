package plan

import (
	"slices"
	"strings"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
)

// OnlyNewTables reports that every table the statement locks was created
// earlier in the same file, so nobody else can be waiting for it. It is for
// lint: required attacks, probes and verdicts use Subjects and NewTable.
func (s Statement) OnlyNewTables() bool {
	return s.NewTable || (len(s.Subjects) > 0 && len(s.CreatedHere) == len(s.Subjects))
}

// markCreatedHere sets Statement.CreatedHere. CREATE TABLE creates an
// unqualified name in the first schema of the search_path, and a later
// statement looks there first. So the same unqualified name means the same new
// table without knowing the path, as long as nothing in between can change
// what it resolves to (#321). It reads the classified statements and changes
// nothing else of them.
func markCreatedHere(stmts []Statement) {
	fresh := map[string]bool{}   // tables an unqualified name still means
	removed := map[string]bool{} // relation names dropped, renamed or temporary: a new table of that name may be in use, or not be meant
	lost := false                // transaction control or relation changes the plan does not model: no later create counts
	for i := range stmts {
		s := &stmts[i]
		if s.TxBoundary || (i > 0 && stmts[i-1].File != s.File) {
			clear(fresh) // SET LOCAL ends with its transaction; each file stands alone
		}
		for _, t := range s.Subjects {
			if fresh[t] && onlyBare(*s, t) {
				s.CreatedHere = append(s.CreatedHere, t)
			}
		}
		lost = lost || (invalidatesTables(s.Statement) && !s.Inert) || (s.Kind == parse.KindTransaction && s.Unknown)
		if lost || !keepsNames(s.Statement) {
			clear(fresh)
		}
		gone := func(table string) {
			removed[relName(table)] = true
			delete(fresh, "public."+relName(table)) // whatever schema it names
		}
		switch {
		case s.Kind == parse.KindDrop && s.Drop.Object == "table":
			for _, n := range s.Drop.Names {
				gone(n)
			}
		case s.Kind == parse.KindRename && s.Rename.Object == "table", s.Kind == parse.KindCreateTable && s.Create.Temp:
			gone(s.Table)
		case s.Kind == parse.KindCreateTable && !lost:
			name := relName(s.Table)
			if s.TableBare && s.Ambiguous == "" && !s.Create.IfNotExists && s.Create.Unsupported == "" &&
				!removed[name] && !strings.HasPrefix(name, "pg_") { // pg_catalog is searched before the path
				fresh[s.Table] = true
			}
		}
	}
}

// onlyBare reports that s names subject t only without a schema, and cannot
// lock a table the plan does not name.
func onlyBare(s Statement, t string) bool {
	if s.Ambiguous != "" || slices.Contains(s.Operations, Unknown) {
		return false
	}
	switch s.Kind {
	case parse.KindIndex, parse.KindRename:
		return s.TableBare
	case parse.KindCreateTable:
		return s.Create.RefsBare
	case parse.KindAlterTable:
		return (s.Table != t || s.TableBare) && !slices.ContainsFunc(s.Alter, func(c parse.AlterCmd) bool {
			// A constraint dropped or validated by name may be a foreign key.
			return c.Op == parse.DropConstraint || c.Op == parse.ValidateConstraint || (c.RefTable == t && !c.RefBare)
		})
	}
	return false
}

// keepsNames reports that ps cannot change what an unqualified table name
// means, or fill a new table. It lists what is known to be safe; a statement
// that may run a function the plan cannot read is not.
func keepsNames(ps parse.Statement) bool {
	switch ps.Kind {
	case parse.KindCreateTable:
		return !ps.Create.Temp
	case parse.KindIndex:
		return strings.Count(ps.SQL, "(") == 1 // only the column list: no expression
	case parse.KindAlterTable:
		return !slices.ContainsFunc(ps.Alter, func(c parse.AlterCmd) bool {
			return c.Op != parse.AddForeignKey && c.Op != parse.AddUnique && (c.Op != parse.AddColumn || c.HasDefault && !c.DefaultConst)
		})
	case parse.KindRename:
		return ps.Rename.Object == "column" || ps.Rename.Object == "constraint" || ps.Rename.Object == "index"
	case parse.KindDrop:
		return !ps.Drop.Cascade && (ps.Drop.Object == "table" || ps.Drop.Object == "index")
	case parse.KindSet:
		return !slices.Contains([]string{"search_path", "all", "role", "session_authorization"}, strings.ToLower(ps.Set.Name))
	case parse.KindTransaction:
		return ps.Txn == "begin"
	}
	return false
}
