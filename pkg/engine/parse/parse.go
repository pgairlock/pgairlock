// Package parse is the adapter over the Postgres parser (wasilibs/go-pgquery,
// libpg_query compiled to WebAssembly, no cgo). It splits a migration file into
// statements with line numbers and extracts parser-neutral facts. No other
// package imports the parser: everything downstream uses the types here.
//
// The WebAssembly module is compiled lazily on the first call (inside the
// library); importing this package costs nothing.
package parse

import (
	"fmt"
	"strconv"
	"strings"

	pg "github.com/pganalyze/pg_query_go/v6"
	pgquery "github.com/wasilibs/go-pgquery"
)

// NoTransactionHeader on the first line marks a file whose statements run one by one in autocommit.
const NoTransactionHeader = "-- pgairlock:no-transaction"

// Kind is the parser-neutral statement kind.
type Kind string

const (
	KindIndex       Kind = "create_index"
	KindAlterTable  Kind = "alter_table"
	KindRename      Kind = "rename"
	KindDrop        Kind = "drop"
	KindSet         Kind = "set"
	KindTransaction Kind = "transaction"
	KindCreateTable Kind = "create_table"
	KindOther       Kind = "other"   // parsed, but not modeled
	KindUnknown     Kind = "unknown" // not parsed (Err is set)
)

// File is a parsed migration file.
type File struct {
	Name          string
	Text          string
	NoTransaction bool
	Statements    []Statement
	Comments      []Comment
}

// Comment is a SQL comment with the line it starts on.
type Comment struct {
	Line int
	Text string
}

// Statement is one statement. SQL is a byte-identical slice of the file
// without leading comments and without the terminating semicolon.
type Statement struct {
	N       int // 1-based position in the file
	Line    int // first line of SQL
	EndLine int // last line of SQL
	SQL     string
	Err     string // parse error; Kind is KindUnknown
	Kind    Kind
	Table   string // schema-qualified primary table, if any

	Index  *Index
	Alter  []AlterCmd
	Rename *Rename
	Drop   *Drop
	Set    *Set
	Txn    string // begin | commit | rollback
}

// Index describes CREATE INDEX.
type Index struct {
	Name       string
	Concurrent bool
	Unique     bool
}

// AlterOp is one ALTER TABLE subcommand kind.
type AlterOp string

const (
	AddColumn          AlterOp = "add_column"
	DropColumn         AlterOp = "drop_column"
	AlterType          AlterOp = "alter_type"
	SetNotNull         AlterOp = "set_not_null"
	AddCheck           AlterOp = "add_check"
	AddForeignKey      AlterOp = "add_fk"
	AddOtherConstraint AlterOp = "add_constraint"
	ValidateConstraint AlterOp = "validate_constraint"
	OtherAlter         AlterOp = "other"
)

// AlterCmd is one ALTER TABLE subcommand.
type AlterCmd struct {
	Op           AlterOp
	Name         string // column or constraint
	NotNull      bool   // add_column: NOT NULL
	HasDefault   bool   // add_column: DEFAULT given
	DefaultConst bool   // add_column: DEFAULT is a constant
	NotValid     bool   // add_check / add_fk: NOT VALID
	RefTable     string // add_fk: referenced table (qualified)
}

func (c AlterCmd) String() string {
	parts := []string{string(c.Op)}
	if c.Name != "" {
		parts = append(parts, c.Name)
	}
	if c.NotNull {
		parts = append(parts, "not_null")
	}
	switch {
	case c.DefaultConst:
		parts = append(parts, "default_const")
	case c.HasDefault:
		parts = append(parts, "default")
	}
	if c.NotValid {
		parts = append(parts, "not_valid")
	}
	if c.RefTable != "" {
		parts = append(parts, "ref="+c.RefTable)
	}
	return strings.Join(parts, " ")
}

// Rename describes ALTER … RENAME.
type Rename struct {
	Object string // table | column | constraint | index | other
	Table  string
	From   string
	To     string
}

// Drop describes DROP.
type Drop struct {
	Object     string // table | index | other
	Names      []string
	Concurrent bool
}

// Set describes SET / SET LOCAL / RESET.
type Set struct {
	Name  string
	Value string // "DEFAULT" for SET … TO DEFAULT and RESET
	Local bool
}

// ParseFile parses a migration file. It never panics and never fails: a
// statement the parser does not understand is returned with Err set.
func ParseFile(name, text string) (f File) {
	f = File{Name: name, Text: text}
	first, _, _ := strings.Cut(text, "\n")
	f.NoTransaction = strings.TrimSpace(first) == NoTransactionHeader
	defer func() {
		if r := recover(); r != nil { // the parser is foreign code: contain it
			f.Statements = []Statement{{N: 1, Line: 1, EndLine: lineOf(text, len(text)), SQL: text, Kind: KindUnknown, Err: fmt.Sprintf("parser panic: %v", r)}}
		}
	}()
	f.Comments = comments(text)

	if tree, err := pgquery.Parse(text); err == nil {
		for _, rs := range tree.GetStmts() {
			start := int(rs.GetStmtLocation())
			end := len(text)
			if rs.GetStmtLen() > 0 {
				end = start + int(rs.GetStmtLen())
			}
			f.add(start, end, rs.GetStmt(), "")
		}
		return f
	}

	// The whole file does not parse: split with the scanner and parse each piece.
	segs, err := split(text)
	if err != nil {
		f.Statements = nil
		f.add(0, len(text), nil, err.Error())
		return f
	}
	for _, sg := range segs {
		piece := text[sg[0]:sg[1]]
		if strings.TrimSpace(stripComments(piece)) == "" {
			continue
		}
		tree, perr := pgquery.Parse(piece)
		switch {
		case perr != nil:
			f.add(sg[0], sg[1], nil, perr.Error())
		case len(tree.GetStmts()) == 0:
		default:
			f.add(sg[0], sg[1], tree.GetStmts()[0].GetStmt(), "")
		}
	}
	return f
}

// add appends the statement text[start:end] (leading comments and space trimmed).
func (f *File) add(start, end int, node *pg.Node, perr string) {
	start = skipNoise(f.Text, start, end)
	sql := strings.TrimRight(f.Text[start:end], " \t\r\n;")
	if sql == "" {
		return
	}
	s := Statement{N: len(f.Statements) + 1, Line: lineOf(f.Text, start), EndLine: lineOf(f.Text, start+len(sql)), SQL: sql}
	if perr != "" || node == nil {
		s.Kind, s.Err = KindUnknown, perr
		if s.Err == "" {
			s.Err = "no statement parsed"
		}
	} else {
		facts(&s, node)
	}
	f.Statements = append(f.Statements, s)
}

// split cuts text at top-level semicolons using the scanner (which knows strings, comments and dollar quotes).
func split(text string) ([][2]int, error) {
	sr, err := pgquery.Scan(text)
	if err != nil {
		return nil, err
	}
	var segs [][2]int
	start := 0
	for _, tok := range sr.GetTokens() {
		if tok.GetToken() == pg.Token_ASCII_59 {
			segs = append(segs, [2]int{start, int(tok.GetStart())})
			start = int(tok.GetEnd())
		}
	}
	segs = append(segs, [2]int{start, len(text)})
	return segs, nil
}

func comments(text string) []Comment {
	sr, err := pgquery.Scan(text)
	if err != nil {
		var out []Comment
		for i, l := range strings.Split(text, "\n") {
			if t := strings.TrimSpace(l); strings.HasPrefix(t, "--") {
				out = append(out, Comment{Line: i + 1, Text: t})
			}
		}
		return out
	}
	var out []Comment
	for _, tok := range sr.GetTokens() {
		if tok.GetToken() == pg.Token_SQL_COMMENT || tok.GetToken() == pg.Token_C_COMMENT {
			out = append(out, Comment{Line: lineOf(text, int(tok.GetStart())), Text: text[tok.GetStart():tok.GetEnd()]})
		}
	}
	return out
}

// skipNoise skips whitespace and comments from start.
func skipNoise(text string, start, end int) int {
	for start < end {
		switch {
		case strings.ContainsRune(" \t\r\n", rune(text[start])):
			start++
		case strings.HasPrefix(text[start:end], "--"):
			if i := strings.IndexByte(text[start:end], '\n'); i >= 0 {
				start += i + 1
			} else {
				return end
			}
		case strings.HasPrefix(text[start:end], "/*"):
			if i := strings.Index(text[start:end], "*/"); i >= 0 {
				start += i + 2
			} else {
				return end
			}
		default:
			return start
		}
	}
	return start
}

func stripComments(s string) string { return s[skipNoise(s, 0, len(s)):] }

func lineOf(text string, off int) int {
	if off > len(text) {
		off = len(text)
	}
	return strings.Count(text[:off], "\n") + 1
}

// qualify returns schema.relname, defaulting the schema to public.
func qualify(rv *pg.RangeVar) string {
	if rv == nil {
		return ""
	}
	schema := rv.GetSchemaname()
	if schema == "" {
		schema = "public"
	}
	return schema + "." + rv.GetRelname()
}

func facts(s *Statement, n *pg.Node) {
	switch {
	case n.GetIndexStmt() != nil:
		x := n.GetIndexStmt()
		s.Kind, s.Table = KindIndex, qualify(x.GetRelation())
		s.Index = &Index{Name: x.GetIdxname(), Concurrent: x.GetConcurrent(), Unique: x.GetUnique()}
	case n.GetAlterTableStmt() != nil:
		x := n.GetAlterTableStmt()
		s.Kind, s.Table = KindAlterTable, qualify(x.GetRelation())
		for _, c := range x.GetCmds() {
			s.Alter = append(s.Alter, alterCmd(c.GetAlterTableCmd()))
		}
	case n.GetRenameStmt() != nil:
		x := n.GetRenameStmt()
		r := &Rename{Table: qualify(x.GetRelation()), From: x.GetSubname(), To: x.GetNewname()}
		switch x.GetRenameType() {
		case pg.ObjectType_OBJECT_TABLE:
			r.Object = "table"
		case pg.ObjectType_OBJECT_COLUMN:
			r.Object = "column"
		case pg.ObjectType_OBJECT_TABCONSTRAINT:
			r.Object = "constraint"
		case pg.ObjectType_OBJECT_INDEX:
			r.Object = "index"
		default:
			r.Object = "other"
		}
		s.Kind, s.Table, s.Rename = KindRename, r.Table, r
	case n.GetDropStmt() != nil:
		x := n.GetDropStmt()
		d := &Drop{Concurrent: x.GetConcurrent()}
		switch x.GetRemoveType() {
		case pg.ObjectType_OBJECT_TABLE:
			d.Object = "table"
		case pg.ObjectType_OBJECT_INDEX:
			d.Object = "index"
		default:
			d.Object = "other"
		}
		for _, o := range x.GetObjects() {
			var parts []string
			for _, it := range o.GetList().GetItems() {
				parts = append(parts, it.GetString_().GetSval())
			}
			if len(parts) == 1 {
				parts = append([]string{"public"}, parts...)
			}
			d.Names = append(d.Names, strings.Join(parts, "."))
		}
		s.Kind, s.Drop = KindDrop, d
		if len(d.Names) > 0 {
			s.Table = d.Names[0]
		}
	case n.GetVariableSetStmt() != nil:
		x := n.GetVariableSetStmt()
		st := &Set{Name: x.GetName(), Local: x.GetIsLocal(), Value: "DEFAULT"}
		if x.GetKind() == pg.VariableSetKind_VAR_SET_VALUE && len(x.GetArgs()) > 0 {
			st.Value = constText(x.GetArgs()[0])
		}
		s.Kind, s.Set = KindSet, st
	case n.GetTransactionStmt() != nil:
		s.Kind = KindTransaction
		switch n.GetTransactionStmt().GetKind() {
		case pg.TransactionStmtKind_TRANS_STMT_BEGIN, pg.TransactionStmtKind_TRANS_STMT_START:
			s.Txn = "begin"
		case pg.TransactionStmtKind_TRANS_STMT_COMMIT:
			s.Txn = "commit"
		case pg.TransactionStmtKind_TRANS_STMT_ROLLBACK:
			s.Txn = "rollback"
		default:
			s.Txn = "other"
		}
	case n.GetCreateStmt() != nil:
		s.Kind, s.Table = KindCreateTable, qualify(n.GetCreateStmt().GetRelation())
	default:
		s.Kind = KindOther
	}
}

func alterCmd(c *pg.AlterTableCmd) AlterCmd {
	out := AlterCmd{Op: OtherAlter, Name: c.GetName()}
	switch c.GetSubtype() {
	case pg.AlterTableType_AT_AddColumn:
		col := c.GetDef().GetColumnDef()
		out = AlterCmd{Op: AddColumn, Name: col.GetColname(), NotNull: col.GetIsNotNull()}
		if col.GetRawDefault() != nil {
			out.HasDefault, out.DefaultConst = true, isConst(col.GetRawDefault())
		}
		for _, cn := range col.GetConstraints() {
			k := cn.GetConstraint()
			switch k.GetContype() {
			case pg.ConstrType_CONSTR_NOTNULL:
				out.NotNull = true
			case pg.ConstrType_CONSTR_DEFAULT:
				out.HasDefault, out.DefaultConst = true, isConst(k.GetRawExpr())
			}
		}
	case pg.AlterTableType_AT_DropColumn:
		out.Op = DropColumn
	case pg.AlterTableType_AT_AlterColumnType:
		out.Op = AlterType
	case pg.AlterTableType_AT_SetNotNull:
		out.Op = SetNotNull
	case pg.AlterTableType_AT_ValidateConstraint:
		out.Op = ValidateConstraint
	case pg.AlterTableType_AT_AddConstraint:
		k := c.GetDef().GetConstraint()
		out = AlterCmd{Op: AddOtherConstraint, Name: k.GetConname(), NotValid: k.GetSkipValidation()}
		switch k.GetContype() {
		case pg.ConstrType_CONSTR_CHECK:
			out.Op = AddCheck
		case pg.ConstrType_CONSTR_FOREIGN:
			out.Op, out.RefTable = AddForeignKey, qualify(k.GetPktable())
		}
	}
	return out
}

// isConst reports whether a default expression is a literal (optionally cast).
func isConst(n *pg.Node) bool {
	if tc := n.GetTypeCast(); tc != nil {
		n = tc.GetArg()
	}
	return n.GetAConst() != nil
}

func constText(n *pg.Node) string {
	c := n.GetAConst()
	switch {
	case c == nil:
		return ""
	case c.GetIval() != nil:
		return strconv.Itoa(int(c.GetIval().GetIval()))
	case c.GetSval() != nil:
		return c.GetSval().GetSval()
	case c.GetFval() != nil:
		return c.GetFval().GetFval()
	case c.GetBoolval() != nil:
		return strconv.FormatBool(c.GetBoolval().GetBoolval())
	}
	return ""
}
