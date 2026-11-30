package parse

import (
	"fmt"
	"strings"

	pg "github.com/pganalyze/pg_query_go/v6"
	pgquery "github.com/wasilibs/go-pgquery"
)

// Schema is the modeled content of a schema dump (pg_dump --schema-only):
// tables with their columns, named constraints and indexes. Every other
// statement is kept in Other, so a comparison can report it instead of
// ignoring it. All SQL is deparsed, so formatting does not matter.
type Schema struct {
	Tables      map[string]*SchemaTable // by qualified table name
	Constraints map[string]SchemaObject // by qualified table name + "." + constraint name
	Indexes     map[string]SchemaObject // by qualified index name
	Other       []SchemaObject          // not modeled; Def is the statement
}

// SchemaObject is one modeled object. Def is the canonical text compared
// between dumps; Create and Drop are the statements that create and drop it.
type SchemaObject struct {
	Line   int
	Table  string // owning table (qualified)
	Name   string
	Def    string
	Create string
	Drop   string
	Inline bool   // a constraint written inside CREATE TABLE
	Ref    string // a foreign key's referenced table (qualified)
}

// SchemaTable is a table. Its Def is everything except the columns and the
// named constraints (options, unnamed constraints, …).
type SchemaTable struct {
	SchemaObject
	Columns []SchemaColumn
	Refs    []string // tables referenced by its inline foreign keys (qualified)
}

// SchemaColumn is a column. Def is its definition apart from the type and unnamed nullability;
// AlterType changes its type to the one in this dump. Type is the type name
// without typmod or pg_catalog, with [] for an array (int4, varchar, int4[]).
type SchemaColumn struct {
	SchemaObject
	AlterType string
	AlterNull string // SET or DROP NOT NULL, with identifiers deparsed
	NotNull   bool
	Type      string
}

// ParseSchema models a schema dump. It never fails: what it cannot model is in Other.
func ParseSchema(name, text string) (s Schema) {
	s = Schema{Tables: map[string]*SchemaTable{}, Constraints: map[string]SchemaObject{}, Indexes: map[string]SchemaObject{}}
	defer func() {
		if r := recover(); r != nil { // the parser is foreign code: contain it
			s.Other = append(s.Other, SchemaObject{Line: 1, Def: fmt.Sprintf("parser panic: %v", r)})
		}
	}()
	for _, st := range ParseFile(name, dropRestrict(text)).Statements {
		o := SchemaObject{Line: st.Line, Def: st.SQL}
		if st.Err == "" {
			if tree, err := pgquery.Parse(st.SQL); err == nil && len(tree.GetStmts()) == 1 {
				n := tree.GetStmts()[0].GetStmt()
				if s.model(o, n) {
					continue
				}
				if d, ok := deparse(n); ok {
					o.Def = d
				}
			}
		}
		s.Other = append(s.Other, o)
	}
	return s
}

// dropRestrict blanks the psql \restrict and \unrestrict lines that pg_dump
// 17.6+ writes with a random key per dump; line numbers stay the same.
func dropRestrict(text string) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if f := strings.Fields(l); len(f) > 0 && (f[0] == `\restrict` || f[0] == `\unrestrict`) {
			lines[i] = ""
		}
	}
	return strings.Join(lines, "\n")
}

func deparse(n *pg.Node) (string, bool) {
	out, err := pgquery.Deparse(&pg.ParseResult{Stmts: []*pg.RawStmt{{Stmt: n}}})
	return out, err == nil && out != ""
}

// deparser collects deparse failures: one failure leaves the statement unmodeled.
type deparser struct{ failed bool }

func (d *deparser) sql(n *pg.Node) string {
	out, ok := deparse(n)
	d.failed = d.failed || !ok
	return out
}

func (d *deparser) alter(rv *pg.RangeVar, c *pg.AlterTableCmd) string {
	return d.sql(&pg.Node{Node: &pg.Node_AlterTableStmt{AlterTableStmt: &pg.AlterTableStmt{Relation: rv,
		Objtype: pg.ObjectType_OBJECT_TABLE, Cmds: []*pg.Node{{Node: &pg.Node_AlterTableCmd{AlterTableCmd: c}}}}}})
}

func (d *deparser) drop(t pg.ObjectType, schema, name string) string {
	items := []*pg.Node{pg.MakeStrNode(schema), pg.MakeStrNode(name)}
	return d.sql(&pg.Node{Node: &pg.Node_DropStmt{DropStmt: &pg.DropStmt{RemoveType: t, Behavior: pg.DropBehavior_DROP_RESTRICT,
		Objects: []*pg.Node{{Node: &pg.Node_List{List: &pg.List{Items: items}}}}}}})
}

// constraint models a named constraint; canon is the table without ONLY, so
// Def does not depend on how the dump attached the constraint.
func (d *deparser) constraint(o SchemaObject, rv, canon *pg.RangeVar, def *pg.Node) SchemaObject {
	k := def.GetConstraint()
	name := k.GetConname()
	o.Name = o.Table + "." + name
	if k.GetContype() == pg.ConstrType_CONSTR_FOREIGN {
		var q Statement
		if o.Ref = q.qualify(k.GetPktable()); q.Ambiguous != "" {
			d.failed = true
		}
	}
	add := func(r *pg.RangeVar) string {
		return d.alter(r, &pg.AlterTableCmd{Subtype: pg.AlterTableType_AT_AddConstraint, Def: def})
	}
	o.Create, o.Def = add(rv), add(canon)
	o.Drop = d.alter(rv, &pg.AlterTableCmd{Subtype: pg.AlterTableType_AT_DropConstraint, Name: name, Behavior: pg.DropBehavior_DROP_RESTRICT})
	return o
}

// model adds n to s if it is a supported statement and reports whether it did.
// A duplicate or a deparse failure leaves the statement unmodeled.
func (s *Schema) model(o SchemaObject, n *pg.Node) bool {
	var q Statement // facts for the relation name
	facts(&q, n)
	if q.Ambiguous != "" || q.Table == "" {
		return false
	}
	schema, _, _ := strings.Cut(q.Table, ".")
	d := &deparser{}
	o.Table = q.Table
	var table *SchemaTable
	var index *SchemaObject
	var cons []SchemaObject
	switch {
	case q.Kind == KindCreateTable && q.Create.Unsupported == "" && s.Tables[q.Table] == nil:
		x := n.GetCreateStmt()
		rv := x.GetRelation()
		table = &SchemaTable{SchemaObject: o}
		table.Name, table.Create, table.Refs = q.Table, d.sql(n), q.Create.Refs
		table.Drop = d.drop(pg.ObjectType_OBJECT_TABLE, schema, rv.GetRelname())
		elts, rest := x.GetTableElts(), []*pg.Node{}
		for _, e := range elts {
			switch {
			case e.GetColumnDef() != nil:
				table.Columns = append(table.Columns, d.column(o, rv, e))
			case e.GetConstraint().GetConname() != "":
				c := d.constraint(o, rv, rv, e)
				c.Inline = true
				cons = append(cons, c)
			default:
				rest = append(rest, e)
			}
		}
		x.TableElts = rest
		table.Def = d.sql(n)
		x.TableElts = elts
	case q.Kind == KindIndex && q.Index.Name != "":
		o.Name = schema + "." + q.Index.Name
		if _, dup := s.Indexes[o.Name]; dup {
			return false
		}
		o.Create = d.sql(n)
		o.Def = o.Create
		o.Drop = d.drop(pg.ObjectType_OBJECT_INDEX, schema, q.Index.Name)
		index = &o
	case q.Kind == KindAlterTable && n.GetAlterTableStmt().GetObjtype() == pg.ObjectType_OBJECT_TABLE:
		x := n.GetAlterTableStmt()
		rv := x.GetRelation()
		canon := &pg.RangeVar{Schemaname: rv.GetSchemaname(), Relname: rv.GetRelname(), Inh: true, Relpersistence: "p"}
		for _, c := range x.GetCmds() {
			cmd := c.GetAlterTableCmd()
			if cmd.GetSubtype() != pg.AlterTableType_AT_AddConstraint || cmd.GetDef().GetConstraint().GetConname() == "" {
				return false
			}
			cons = append(cons, d.constraint(o, rv, canon, cmd.GetDef()))
		}
	}
	if d.failed || (table == nil && index == nil && len(cons) == 0) {
		return false
	}
	for _, c := range cons {
		if _, dup := s.Constraints[c.Name]; dup {
			return false
		}
	}
	for _, c := range cons {
		s.Constraints[c.Name] = c
	}
	if table != nil {
		s.Tables[q.Table] = table
	}
	if index != nil {
		s.Indexes[index.Name] = *index
	}
	return true
}

// column models one column: Def is its ADD COLUMN with a placeholder type.
func (d *deparser) column(o SchemaObject, rv *pg.RangeVar, e *pg.Node) SchemaColumn {
	col := e.GetColumnDef()
	c := SchemaColumn{SchemaObject: o}
	c.Name = o.Table + "." + col.GetColname()
	add := &pg.AlterTableCmd{Subtype: pg.AlterTableType_AT_AddColumn, Def: e}
	c.Create = d.alter(rv, add)
	c.Drop = d.alter(rv, &pg.AlterTableCmd{Subtype: pg.AlterTableType_AT_DropColumn, Name: col.GetColname(), Behavior: pg.DropBehavior_DROP_RESTRICT})
	c.AlterType = d.alter(rv, &pg.AlterTableCmd{Subtype: pg.AlterTableType_AT_AlterColumnType, Name: col.GetColname(),
		Def: &pg.Node{Node: &pg.Node_ColumnDef{ColumnDef: &pg.ColumnDef{TypeName: col.GetTypeName()}}}})
	tn := col.TypeName
	var names []string
	for _, n := range tn.GetNames() {
		names = append(names, n.GetString_().GetSval())
	}
	c.Type = strings.TrimPrefix(strings.Join(names, "."), "pg_catalog.")
	if len(tn.GetArrayBounds()) > 0 {
		c.Type += "[]"
	}
	// Separate only unnamed nullability; named constraints remain visible in Def.
	constraints := col.Constraints
	var rest []*pg.Node
	for _, node := range constraints {
		k := node.GetConstraint()
		if k != nil && k.GetConname() == "" && (k.GetContype() == pg.ConstrType_CONSTR_NOTNULL || k.GetContype() == pg.ConstrType_CONSTR_NULL) {
			c.NotNull = k.GetContype() == pg.ConstrType_CONSTR_NOTNULL
		} else {
			rest = append(rest, node)
		}
	}
	subtype := pg.AlterTableType_AT_DropNotNull
	if c.NotNull {
		subtype = pg.AlterTableType_AT_SetNotNull
	}
	c.AlterNull = d.alter(rv, &pg.AlterTableCmd{Subtype: subtype, Name: col.GetColname()})
	col.Constraints = rest
	col.TypeName = &pg.TypeName{Names: []*pg.Node{pg.MakeStrNode("any")}}
	c.Def = d.alter(rv, add)
	col.TypeName = tn
	col.Constraints = constraints
	return c
}
