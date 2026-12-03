package plan

import (
	"slices"
	"strings"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
)

// CREATE TABLE creates an unqualified name in the first schema of the
// search_path, and a later statement looks there first. So the same
// unqualified name means the same new table without knowing the path, as long
// as nothing in between can change what it resolves to (#321). Without a
// confirmed path the statement still stays unknown: never green.

// isFresh reports that every mention of subject t in ps is an unqualified name
// that still means a table created earlier in the file.
func (st *state) isFresh(ps parse.Statement, t string) bool {
	if !st.fresh[t] || st.txnBroken || ps.Ambiguous != "" {
		return false
	}
	switch ps.Kind {
	case parse.KindIndex, parse.KindRename:
		return ps.TableBare
	case parse.KindCreateTable:
		return ps.Create.RefsBare
	case parse.KindAlterTable:
		named := ps.Table == t
		for _, c := range ps.Alter {
			if c.RefTable == t {
				if !c.RefBare {
					return false
				}
				named = true
			}
		}
		// Not named: the referenced table of a constraint being validated or dropped.
		return named && (ps.Table != t || ps.TableBare)
	}
	return false
}

// trackFresh updates fresh after ps.
func (st *state) trackFresh(ps parse.Statement) {
	if !keepsNames(ps) {
		clear(st.fresh)
	}
	gone := func(table string) {
		st.removed[relName(table)] = true
		delete(st.fresh, "public."+relName(table)) // whatever schema it names
	}
	switch {
	case ps.Kind == parse.KindDrop && ps.Drop.Object == "table":
		for _, n := range ps.Drop.Names {
			gone(n)
		}
	case ps.Kind == parse.KindRename && ps.Rename.Object == "table":
		gone(ps.Table)
	case ps.Kind == parse.KindCreateTable:
		name := relName(ps.Table)
		// pg_temp and pg_catalog are searched before the path.
		if ps.TableBare && ps.Ambiguous == "" && !ps.Create.IfNotExists && ps.Create.Unsupported == "" && !st.creationUnknown && !st.txnBroken &&
			!st.removed[name] && !st.temp[name] && !strings.HasPrefix(name, "pg_") {
			st.fresh[ps.Table] = true
		}
	}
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
