// Package diff derives the DDL that turns one schema dump into another for a
// supported subset: add and drop table, column, index and constraint, and a
// column type change. A changed index or constraint is dropped and re-added.
// Every other difference is returned as Unknown; nothing is ignored.
package diff

import (
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
)

// Op is the kind of a derived statement.
type Op string

const (
	CreateTable    Op = "create_table"
	DropTable      Op = "drop_table"
	AddColumn      Op = "add_column"
	DropColumn     Op = "drop_column"
	AlterType      Op = "alter_column_type"
	CreateIndex    Op = "create_index"
	DropIndex      Op = "drop_index"
	AddConstraint  Op = "add_constraint"
	DropConstraint Op = "drop_constraint"
)

// Statement is one derived DDL statement (without the semicolon).
type Statement struct {
	Op     Op     `json:"op"`
	Object string `json:"object"`
	SQL    string `json:"sql"`
}

// Unknown is a difference that is not derived. Side is old, new or both; Line
// is in the old dump for old, otherwise in the new dump.
type Unknown struct {
	Side   string `json:"side"`
	Line   int    `json:"line"`
	Object string `json:"object"`
	Reason string `json:"reason"`
	SQL    string `json:"sql"`
}

// Result is the derived statements, in a safe order (foreign keys dropped
// first and added last), and the unknowns.
type Result struct {
	Statements []Statement `json:"statements"`
	Unknown    []Unknown   `json:"unknown"`
}

// Schemas compares two modeled dumps.
func Schemas(old, new parse.Schema) Result {
	r := Result{Statements: []Statement{}, Unknown: []Unknown{}}
	emit := func(op Op, o parse.SchemaObject, sql string) {
		r.Statements = append(r.Statements, Statement{Op: op, Object: o.Name, SQL: sql})
	}
	unknown := func(side string, o parse.SchemaObject, reason string) {
		sql := o.Create // the new definition, or the statement itself when not modeled
		if sql == "" {
			sql = o.Def
		}
		r.Unknown = append(r.Unknown, Unknown{Side: side, Line: o.Line, Object: o.Name, Reason: reason, SQL: sql})
	}
	gone := func(table string) bool { return old.Tables[table] != nil && new.Tables[table] == nil }
	fresh := func(table string) bool { return new.Tables[table] != nil && old.Tables[table] == nil }

	// Constraints and indexes that are dropped or changed, foreign keys
	// first. A dropped table takes its own, except a foreign key to another
	// dropped table, which would block dropping that table first.
	isFK := func(o parse.SchemaObject) bool { return o.Ref != "" }
	notFK := func(o parse.SchemaObject) bool { return o.Ref == "" }
	// A foreign key depends on a key or unique index of its referenced
	// table: when one of those is replaced, the foreign key is rebuilt too.
	rekeyed := map[string]bool{}
	for _, pair := range [][2]map[string]parse.SchemaObject{{old.Constraints, new.Constraints}, {old.Indexes, new.Indexes}} {
		for k, o := range pair[0] {
			if notFK(o) && o.Def != pair[1][k].Def && (strings.Contains(o.Def, "PRIMARY KEY") || strings.Contains(o.Def, "UNIQUE")) {
				rekeyed[o.Table] = true
			}
		}
	}
	changed := func(o, other parse.SchemaObject) bool {
		return o.Def != other.Def || (isFK(o) && rekeyed[o.Ref])
	}
	drops := func(oldSet, newSet map[string]parse.SchemaObject, op Op, pick func(parse.SchemaObject) bool) {
		for _, k := range slices.Sorted(maps.Keys(oldSet)) {
			o := oldSet[k]
			// A dropped table's foreign key to another table goes first too:
			// that table may be dropped or have its key replaced before.
			if pick(o) && (gone(o.Table) && isFK(o) && o.Ref != o.Table || !gone(o.Table) && changed(o, newSet[k])) {
				emit(op, o, o.Drop)
			}
		}
	}
	drops(old.Constraints, new.Constraints, DropConstraint, isFK)
	drops(old.Constraints, new.Constraints, DropConstraint, notFK)
	drops(old.Indexes, new.Indexes, DropIndex, notFK)
	for _, k := range slices.Sorted(maps.Keys(old.Tables)) {
		if gone(k) {
			emit(DropTable, old.Tables[k].SchemaObject, old.Tables[k].Drop)
		}
	}
	// Column changes. A type change of a table that a statement diff does
	// not model refers to (a view, a function, …) would fail or break it;
	// an added column with an inline foreign key waits for the other added
	// columns and keys.
	referenced := func(table string) bool {
		_, rel, _ := strings.Cut(table, ".")
		re := regexp.MustCompile(`(^|[^\w.])(` + regexp.QuoteMeta(table) + `|` + regexp.QuoteMeta(rel) + `)($|[^\w])`)
		return slices.ContainsFunc(append(slices.Clone(old.Other), new.Other...), func(o parse.SchemaObject) bool { return re.MatchString(o.Def) })
	}
	var deferred []Statement
	colEmit := func(op Op, o parse.SchemaObject, sql string) {
		switch {
		case op == AlterType && referenced(o.Table):
			unknown("both", o, "type change on "+o.Table+", which a statement not modeled by diff refers to (a view, function, trigger, …); rebuild that by hand")
		case op == AddColumn && strings.Contains(sql, " REFERENCES "):
			deferred = append(deferred, Statement{Op: op, Object: o.Name, SQL: sql})
		default:
			emit(op, o, sql)
		}
	}
	// New tables after the new tables their inline foreign keys reference.
	var pending []string
	for _, k := range slices.Sorted(maps.Keys(new.Tables)) {
		if fresh(k) {
			pending = append(pending, k)
		}
	}
	for len(pending) > 0 {
		var later []string
		for _, k := range pending {
			if slices.ContainsFunc(new.Tables[k].Refs, func(ref string) bool { return ref != k && slices.Contains(pending, ref) }) {
				later = append(later, k)
			} else {
				emit(CreateTable, new.Tables[k].SchemaObject, new.Tables[k].Create)
			}
		}
		if len(later) == len(pending) { // a cycle: no order works with inline foreign keys
			for _, k := range later {
				unknown("new", new.Tables[k].SchemaObject, "inline foreign keys form a cycle between new tables; move them to ALTER TABLE … ADD CONSTRAINT")
				emit(CreateTable, new.Tables[k].SchemaObject, new.Tables[k].Create)
			}
			break
		}
		pending = later
	}
	for _, k := range slices.Sorted(maps.Keys(new.Tables)) {
		if o := old.Tables[k]; o != nil {
			columns(o, new.Tables[k], colEmit, unknown)
		}
	}
	// Keys and unique indexes exist before the foreign keys that reference them.
	adds := func(oldSet, newSet map[string]parse.SchemaObject, op Op, pick func(parse.SchemaObject) bool) {
		for _, k := range slices.Sorted(maps.Keys(newSet)) {
			n := newSet[k]
			if pick(n) && changed(n, oldSet[k]) && !(n.Inline && fresh(n.Table)) {
				emit(op, n, n.Create)
			}
		}
	}
	adds(old.Constraints, new.Constraints, AddConstraint, notFK)
	adds(old.Indexes, new.Indexes, CreateIndex, notFK)
	r.Statements = append(r.Statements, deferred...)
	adds(old.Constraints, new.Constraints, AddConstraint, isFK)

	// Statements that are not modeled are compared as text, with multiplicity.
	left := map[string]int{}
	for _, o := range new.Other {
		left[o.Def]++
	}
	for _, o := range old.Other {
		if left[o.Def] > 0 {
			left[o.Def]--
			continue
		}
		unknown("old", o, "not modeled by diff; only in the old dump")
	}
	for _, o := range new.Other {
		if left[o.Def] > 0 {
			left[o.Def]--
			unknown("new", o, "not modeled by diff; only in the new dump")
		}
	}
	return r
}

// columns compares the columns of a table present in both dumps.
func columns(o, n *parse.SchemaTable, emit func(Op, parse.SchemaObject, string), unknown func(string, parse.SchemaObject, string)) {
	if o.Def != n.Def {
		unknown("both", n.SchemaObject, "table definition changed beyond columns and named constraints (options, unnamed constraints)")
	}
	byName := func(cs []parse.SchemaColumn) map[string]parse.SchemaColumn {
		m := map[string]parse.SchemaColumn{}
		for _, c := range cs {
			m[c.Name] = c
		}
		return m
	}
	oldCols, newCols := byName(o.Columns), byName(n.Columns)
	var result, added []string // column order after the derived statements
	for _, c := range o.Columns {
		if _, kept := newCols[c.Name]; !kept {
			emit(DropColumn, c.SchemaObject, c.Drop)
		} else {
			result = append(result, c.Name)
		}
	}
	var want []string
	for _, c := range n.Columns {
		want = append(want, c.Name)
		oc, had := oldCols[c.Name]
		switch {
		case !had:
			emit(AddColumn, c.SchemaObject, c.Create)
			added = append(added, c.Name)
		case oc.AlterType != c.AlterType && !implicitCast(oc.Type, c.Type):
			unknown("both", c.SchemaObject, "type change from "+oc.Type+" to "+c.Type+" has no implicit or assignment cast; it needs USING")
		case oc.AlterType != c.AlterType:
			emit(AlterType, c.SchemaObject, c.AlterType)
		}
		if had && oc.Def != c.Def {
			unknown("both", c.SchemaObject, "column definition changed (default, nullability, collation or inline constraint)")
		}
	}
	if !slices.Equal(append(result, added...), want) {
		unknown("both", n.SchemaObject, "column order differs; ADD COLUMN appends at the end")
	}
}

// castGroups are built-in types between which every pair has an implicit or
// assignment cast (pg_cast on PG 17), so ALTER COLUMN … TYPE needs no USING.
var castGroups = [][]string{
	{"int2", "int4", "int8", "numeric", "float4", "float8"},
	{"text", "varchar", "bpchar"},
	{"date", "timestamp", "timestamptz"},
}

// implicitCast reports whether a column of type from converts to type to
// without USING: the same type (another typmod) or a pair in one cast group.
func implicitCast(from, to string) bool {
	if from == to {
		return true
	}
	for _, g := range castGroups {
		if slices.Contains(g, from) && slices.Contains(g, to) {
			return true
		}
	}
	return false
}

// PlanOptions tells the plan which indexes and constraints exist before the
// derived statements run, so that it can model their drops. Dumps are
// schema-qualified, so no search_path is assumed.
func PlanOptions(old parse.Schema) plan.Options {
	o := plan.Options{Indexes: map[string]string{}, Constraints: map[string]string{}}
	for name, ix := range old.Indexes {
		o.Indexes[name] = ix.Table
	}
	for name, c := range old.Constraints {
		o.Constraints[name] = c.Ref
	}
	return o
}
