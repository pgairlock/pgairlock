package parse

import (
	pg "github.com/pganalyze/pg_query_go/v6"
	pgquery "github.com/wasilibs/go-pgquery"
)

// DeferForeignKeys splits a CREATE TABLE or ADD COLUMN into its definition
// without inline foreign keys and separate ALTER TABLE additions. Unnamed
// constraints remain unnamed so PostgreSQL assigns their normal names.
func DeferForeignKeys(sql string) (base string, foreignKeys []string, ok bool) {
	tree, err := pgquery.Parse(sql)
	if err != nil || len(tree.GetStmts()) != 1 {
		return "", nil, false
	}
	n := tree.GetStmts()[0].GetStmt()
	d := &deparser{}
	var rv *pg.RangeVar
	var elements []*pg.Node
	switch {
	case n.GetCreateStmt() != nil:
		rv = n.GetCreateStmt().GetRelation()
		elements = n.GetCreateStmt().GetTableElts()
	case n.GetAlterTableStmt() != nil:
		x := n.GetAlterTableStmt()
		if len(x.GetCmds()) != 1 || x.GetCmds()[0].GetAlterTableCmd().GetSubtype() != pg.AlterTableType_AT_AddColumn {
			return "", nil, false
		}
		rv = x.GetRelation()
		elements = []*pg.Node{x.GetCmds()[0].GetAlterTableCmd().GetDef()}
	default:
		return "", nil, false
	}
	extract := func(e *pg.Node, column string) bool {
		c := e.GetConstraint()
		if c == nil || c.GetContype() != pg.ConstrType_CONSTR_FOREIGN {
			return false
		}
		if column != "" {
			c.FkAttrs = []*pg.Node{pg.MakeStrNode(column)}
		}
		foreignKeys = append(foreignKeys, d.alter(rv, &pg.AlterTableCmd{Subtype: pg.AlterTableType_AT_AddConstraint, Def: e}))
		return true
	}
	var kept []*pg.Node
	for _, e := range elements {
		if col := e.GetColumnDef(); col != nil {
			var constraints []*pg.Node
			cs := col.GetConstraints()
			for i := 0; i < len(cs); i++ {
				c := cs[i]
				if fk := c.GetConstraint(); fk.GetContype() == pg.ConstrType_CONSTR_FOREIGN {
					// Column constraint attributes are separate AST nodes.
				attrs:
					for i+1 < len(cs) {
						switch cs[i+1].GetConstraint().GetContype() {
						case pg.ConstrType_CONSTR_ATTR_DEFERRABLE:
							fk.Deferrable = true
						case pg.ConstrType_CONSTR_ATTR_NOT_DEFERRABLE:
							fk.Deferrable = false
						case pg.ConstrType_CONSTR_ATTR_DEFERRED:
							fk.Initdeferred = true
						case pg.ConstrType_CONSTR_ATTR_IMMEDIATE:
							fk.Initdeferred = false
						default:
							break attrs
						}
						i++
					}
				}
				if !extract(c, col.GetColname()) {
					constraints = append(constraints, c)
				}
			}
			col.Constraints = constraints
		} else if extract(e, "") {
			continue
		}
		kept = append(kept, e)
	}
	if x := n.GetCreateStmt(); x != nil {
		x.TableElts = kept
	}
	base = d.sql(n)
	return base, foreignKeys, !d.failed
}
