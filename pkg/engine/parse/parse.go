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
	"slices"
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
	KindDML         Kind = "dml"     // DELETE or UPDATE of a table (Table)
	KindOther       Kind = "other"   // parsed, but not modeled
	KindUnknown     Kind = "unknown" // not parsed (Err is set)
)

// File is a parsed migration file.
type File struct {
	schema string // what an unqualified name is written with (ParseFileIn)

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
	schema string // File.schema

	N       int // 1-based position in the file
	Line    int // first line of SQL
	EndLine int // last line of SQL
	SQL     string
	Err     string // parse error; Kind is KindUnknown
	Kind    Kind
	Table   string // schema-qualified primary table, if any

	// Ambiguous is set when a relation name cannot be written as schema.name
	// (a component contains a dot); the plan treats the statement as unknown.
	Ambiguous string
	// Unqualified reports that some relation has no explicit schema; it is
	// resolved as public, which holds only while search_path is unchanged.
	Unqualified bool
	// TableBare reports that Table itself is written without a schema
	// (Unqualified may come from another relation, such as a referenced table).
	TableBare bool
	// Inert marks a KindOther statement that cannot remove, move or fill a
	// table: CREATE TYPE … AS ENUM and CREATE SCHEMA public. Any other new
	// schema may be the "$user" one, where later tables are then created.
	Inert bool

	Index  *Index
	Alter  []AlterCmd
	Rename *Rename
	Drop   *Drop
	Set    *Set
	Txn    string // begin | commit | rollback | savepoint | release | rollback_to | other
	Chain  bool   // COMMIT AND CHAIN / ROLLBACK AND CHAIN: a new transaction starts
	Create *CreateTable
	// ReindexConcurrently: REINDEX … CONCURRENTLY, except SYSTEM, which
	// PostgreSQL rejects.
	ReindexConcurrently bool `json:"-"`
}

// CreateTable describes CREATE TABLE.
type CreateTable struct {
	Constraints []AlterCmd // explicitly named constraints; generated names are not inferred
	IfNotExists bool
	Temp        bool     // TEMP/TEMPORARY or created in pg_temp: not a permanent table
	Refs        []string // tables referenced by inline or table-level foreign keys (qualified)
	RefsBare    bool     // every reference is written without a schema
	Unsupported string   // a form the plan does not model (INHERITS, PARTITION OF, …)
}

// Index describes CREATE INDEX.
type Index struct {
	Name        string
	Concurrent  bool
	Unique      bool
	IfNotExists bool // skipped when the name exists: it does not prove the index is new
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
	AddUnique          AlterOp = "add_unique" // UNIQUE or PRIMARY KEY table constraint
	AddOtherConstraint AlterOp = "add_constraint"
	ValidateConstraint AlterOp = "validate_constraint"
	DropConstraint     AlterOp = "drop_constraint"
	OtherAlter         AlterOp = "other"
)

// AlterCmd is one ALTER TABLE subcommand.
type AlterCmd struct {
	Op           AlterOp
	Name         string // column or constraint
	NotNull      bool   // add_column: NOT NULL
	HasDefault   bool   // add_column: DEFAULT given
	DefaultConst bool   // add_column: DEFAULT is a constant
	Filled       bool   `json:"-"` // add_column: PostgreSQL validates the column's foreign keys (DEFAULT, generated or serial; not identity, seen on 17.12)
	NotValid     bool   // add_check / add_fk: NOT VALID
	RefTable     string // add_fk: referenced table (qualified)
	RefBare      bool   // add_fk: the referenced table is written without a schema
	Inline       bool   // add_check / add_fk / other: an inline constraint of an added column
	Cascade      bool   // drop_constraint: CASCADE
	UsingIndex   bool   // add_unique: USING INDEX (attaches an existing index)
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
	if c.UsingIndex {
		parts = append(parts, "using_index")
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
	Cascade    bool
	IfExists   bool
}

// Set describes SET / SET LOCAL / RESET. RESET ALL has Name "ALL".
type Set struct {
	Name  string
	Value string // "DEFAULT" for SET … TO DEFAULT and RESET
	Local bool
}

// NoTransaction reports whether the trimmed first line is NoTransactionHeader.
// A leading UTF-8 BOM is ignored; markers on later lines have no effect.
func NoTransaction(text string) bool {
	first, _, _ := strings.Cut(strings.TrimPrefix(text, "\ufeff"), "\n")
	return strings.TrimSpace(first) == NoTransactionHeader
}

// ParseFile parses a migration file. It never panics and never fails: a
// statement the parser does not understand is returned with Err set.
func ParseFile(name, text string) File { return ParseFileIn(name, text, "public") }

// ParseFileIn is ParseFile for a session whose first search path schema is
// schema: an unqualified name is written schema.<name>. It stays Unqualified.
func ParseFileIn(name, text, schema string) (f File) {
	f = File{schema: schema, Name: name, Text: strings.TrimPrefix(text, "\ufeff"), NoTransaction: NoTransaction(text)}
	text = f.Text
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
	raw := start
	start = skipNoise(f.Text, start, end)
	sql := strings.TrimRight(f.Text[start:end], " \t\r\n;")
	if sql == "" && perr != "" {
		// The failure is in the noise itself (e.g. an unterminated block
		// comment): keep it as an unknown statement, never an empty plan.
		start, sql = raw, strings.TrimSpace(f.Text[raw:end])
	}
	if sql == "" {
		return
	}
	s := Statement{schema: f.schema, N: len(f.Statements) + 1, Line: lineOf(f.Text, start), EndLine: lineOf(f.Text, start+len(sql)), SQL: sql}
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
			if start = blockCommentEnd(text, start, end); start < 0 {
				return end
			}
		default:
			return start
		}
	}
	return start
}

// blockCommentEnd returns the offset after the block comment at start;
// block comments nest in Postgres. It returns -1 for an unterminated comment.
func blockCommentEnd(text string, start, end int) int {
	depth := 0
	for i := start; i+1 < end; i++ {
		switch {
		case text[i] == '/' && text[i+1] == '*':
			depth++
			i++
		case text[i] == '*' && text[i+1] == '/':
			depth--
			i++
			if depth == 0 {
				return i + 1
			}
		}
	}
	return -1
}

func stripComments(s string) string { return s[skipNoise(s, 0, len(s)):] }

func lineOf(text string, off int) int {
	if off > len(text) {
		off = len(text)
	}
	return strings.Count(text[:off], "\n") + 1
}

// qualify returns schema.relname, defaulting the schema to the file's (public). A name
// that cannot be written unambiguously as schema.relname (a component with a
// dot, or a catalog name) is recorded in s.Ambiguous; an unqualified name sets
// s.Unqualified (it is public only while search_path is unchanged).
func (s *Statement) qualify(rv *pg.RangeVar) string {
	if rv == nil {
		return ""
	}
	parts := []string{rv.GetRelname()}
	if rv.GetSchemaname() != "" {
		parts = []string{rv.GetSchemaname(), rv.GetRelname()}
	}
	if rv.GetCatalogname() != "" {
		parts = append([]string{rv.GetCatalogname()}, parts...)
	}
	return s.qualifyParts(parts)
}

// bare reports that the relation is written without a schema.
func bare(rv *pg.RangeVar) bool {
	return rv != nil && rv.GetSchemaname() == "" && rv.GetCatalogname() == ""
}

func (s *Statement) qualifyParts(parts []string) string {
	for _, p := range parts {
		if strings.Contains(p, ".") && s.Ambiguous == "" {
			s.Ambiguous = fmt.Sprintf("identifier %q contains a dot", p)
		}
	}
	switch len(parts) {
	case 1:
		s.Unqualified = true
		if strings.Contains(s.schema, ".") && s.Ambiguous == "" {
			s.Ambiguous = fmt.Sprintf("default schema %q contains a dot", s.schema)
		}
		return s.schema + "." + parts[0]
	case 2:
	default:
		if s.Ambiguous == "" {
			s.Ambiguous = "catalog-qualified name " + strings.Join(parts, ".")
		}
	}
	return strings.Join(parts, ".")
}

func facts(s *Statement, n *pg.Node) {
	switch {
	case n.GetIndexStmt() != nil:
		x := n.GetIndexStmt()
		s.Kind, s.Table, s.TableBare = KindIndex, s.qualify(x.GetRelation()), bare(x.GetRelation())
		s.Index = &Index{Name: x.GetIdxname(), Concurrent: x.GetConcurrent(), Unique: x.GetUnique(), IfNotExists: x.GetIfNotExists()}
	case n.GetAlterTableStmt() != nil:
		x := n.GetAlterTableStmt()
		s.Kind, s.Table, s.TableBare = KindAlterTable, s.qualify(x.GetRelation()), bare(x.GetRelation())
		for _, c := range x.GetCmds() {
			s.Alter = append(s.Alter, s.alterCmd(c.GetAlterTableCmd())...)
		}
	case n.GetRenameStmt() != nil:
		x := n.GetRenameStmt()
		r := &Rename{Table: s.qualify(x.GetRelation()), From: x.GetSubname(), To: x.GetNewname()}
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
		s.Kind, s.Table, s.Rename, s.TableBare = KindRename, r.Table, r, bare(x.GetRelation())
	case n.GetDropStmt() != nil:
		x := n.GetDropStmt()
		d := &Drop{Concurrent: x.GetConcurrent(), Cascade: x.GetBehavior() == pg.DropBehavior_DROP_CASCADE, IfExists: x.GetMissingOk()}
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
			d.Names = append(d.Names, s.qualifyParts(parts))
		}
		s.Kind, s.Drop = KindDrop, d
		if len(d.Names) > 0 {
			s.Table = d.Names[0]
		}
	case n.GetVariableSetStmt() != nil:
		x := n.GetVariableSetStmt()
		st := &Set{Name: x.GetName(), Local: x.GetIsLocal(), Value: "DEFAULT"}
		if x.GetKind() == pg.VariableSetKind_VAR_RESET_ALL {
			st.Name = "ALL"
		}
		if x.GetKind() == pg.VariableSetKind_VAR_SET_VALUE && len(x.GetArgs()) > 0 {
			st.Value = constText(x.GetArgs()[0])
		}
		s.Kind, s.Set = KindSet, st
	case n.GetTransactionStmt() != nil:
		s.Kind = KindTransaction
		s.Chain = n.GetTransactionStmt().GetChain()
		switch n.GetTransactionStmt().GetKind() {
		case pg.TransactionStmtKind_TRANS_STMT_BEGIN, pg.TransactionStmtKind_TRANS_STMT_START:
			s.Txn = "begin"
		case pg.TransactionStmtKind_TRANS_STMT_COMMIT:
			s.Txn = "commit"
		case pg.TransactionStmtKind_TRANS_STMT_ROLLBACK:
			s.Txn = "rollback"
		case pg.TransactionStmtKind_TRANS_STMT_SAVEPOINT:
			s.Txn = "savepoint"
		case pg.TransactionStmtKind_TRANS_STMT_RELEASE:
			s.Txn = "release"
		case pg.TransactionStmtKind_TRANS_STMT_ROLLBACK_TO:
			s.Txn = "rollback_to"
		default:
			s.Txn = "other"
		}
	case n.GetCreateStmt() != nil:
		x := n.GetCreateStmt()
		s.Kind, s.Table, s.TableBare = KindCreateTable, s.qualify(x.GetRelation()), bare(x.GetRelation())
		ct := &CreateTable{IfNotExists: x.GetIfNotExists(), RefsBare: true}
		if rv := x.GetRelation(); rv != nil && (rv.GetRelpersistence() == "t" || strings.HasPrefix(rv.GetSchemaname(), "pg_temp")) {
			ct.Temp = true
		}
		switch {
		case ct.Temp:
			ct.Unsupported = "TEMPORARY"
		case len(x.GetInhRelations()) > 0 && x.GetPartbound() != nil:
			ct.Unsupported = "PARTITION OF"
		case len(x.GetInhRelations()) > 0:
			ct.Unsupported = "INHERITS"
		case x.GetOfTypename() != nil:
			ct.Unsupported = "OF type"
		}
		addConstraint := func(k *pg.Constraint) {
			c := AlterCmd{Name: k.GetConname()}
			switch k.GetContype() {
			case pg.ConstrType_CONSTR_CHECK:
				c.Op = AddCheck
			case pg.ConstrType_CONSTR_UNIQUE, pg.ConstrType_CONSTR_PRIMARY:
				c.Op = AddUnique
			case pg.ConstrType_CONSTR_FOREIGN:
				c.Op, c.RefTable, c.RefBare = AddForeignKey, s.qualify(k.GetPktable()), bare(k.GetPktable())
				ct.RefsBare = ct.RefsBare && c.RefBare
				if c.RefTable != "" && !slices.Contains(ct.Refs, c.RefTable) {
					ct.Refs = append(ct.Refs, c.RefTable)
				}
			}
			if c.Name != "" && c.Op != "" {
				ct.Constraints = append(ct.Constraints, c)
			}
		}
		for _, e := range x.GetTableElts() {
			if col := e.GetColumnDef(); col != nil {
				for _, cn := range col.GetConstraints() {
					addConstraint(cn.GetConstraint())
				}
			}
			if k := e.GetConstraint(); k != nil {
				addConstraint(k)
			}
			if e.GetTableLikeClause() != nil && ct.Unsupported == "" {
				ct.Unsupported = "LIKE"
			}
		}
		for _, k := range x.GetConstraints() {
			addConstraint(k.GetConstraint())
		}
		s.Create = ct
	case n.GetDeleteStmt() != nil:
		s.Kind, s.Table = KindDML, s.qualify(n.GetDeleteStmt().GetRelation())
	case n.GetUpdateStmt() != nil:
		s.Kind, s.Table = KindDML, s.qualify(n.GetUpdateStmt().GetRelation())
	case n.GetReindexStmt() != nil:
		x := n.GetReindexStmt()
		s.Kind = KindOther
		for _, p := range x.GetParams() {
			if d := p.GetDefElem(); d.GetDefname() == "concurrently" { // the last one wins, as in PostgreSQL
				v := strings.ToLower(d.GetArg().GetString_().GetSval())
				s.ReindexConcurrently = x.GetKind() != pg.ReindexObjectType_REINDEX_OBJECT_SYSTEM &&
					(d.GetArg() == nil || v == "true" || v == "on" || d.GetArg().GetInteger().GetIval() == 1)
			}
		}
	default:
		s.Kind = KindOther
		sch := n.GetCreateSchemaStmt()
		s.Inert = n.GetCreateEnumStmt() != nil || (sch != nil && sch.GetSchemaname() == "public" && len(sch.GetSchemaElts()) == 0)
	}
}

// isSerial reports a serial pseudo-type: integer with a sequence default.
func isSerial(t *pg.TypeName) bool {
	n := t.GetNames()
	if len(n) != 1 {
		return false
	}
	switch strings.ToLower(n[0].GetString_().GetSval()) {
	case "serial", "serial2", "serial4", "serial8", "smallserial", "bigserial":
		return true
	}
	return false
}

// alterCmd returns the subcommand, followed by one entry per inline
// constraint of an added column other than NULL, NOT NULL and DEFAULT.
func (s *Statement) alterCmd(c *pg.AlterTableCmd) []AlterCmd {
	out := AlterCmd{Op: OtherAlter, Name: c.GetName()}
	var inline []AlterCmd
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
			case pg.ConstrType_CONSTR_NULL:
			case pg.ConstrType_CONSTR_CHECK:
				inline = append(inline, AlterCmd{Op: AddCheck, Name: k.GetConname(), NotValid: k.GetSkipValidation(), Inline: true})
			case pg.ConstrType_CONSTR_FOREIGN:
				inline = append(inline, AlterCmd{Op: AddForeignKey, Name: k.GetConname(), NotValid: k.GetSkipValidation(),
					RefTable: s.qualify(k.GetPktable()), RefBare: bare(k.GetPktable()), Inline: true})
			default: // UNIQUE, PRIMARY KEY, GENERATED, IDENTITY, …: not modeled
				out.Filled = out.Filled || k.GetContype() == pg.ConstrType_CONSTR_GENERATED
				inline = append(inline, AlterCmd{Op: OtherAlter, Name: strings.ToLower(strings.TrimPrefix(k.GetContype().String(), "CONSTR_")), Inline: true})
			}
		}
		out.Filled = out.Filled || out.HasDefault || isSerial(col.GetTypeName())
	case pg.AlterTableType_AT_DropColumn:
		out.Op = DropColumn
	case pg.AlterTableType_AT_AlterColumnType:
		out.Op = AlterType
	case pg.AlterTableType_AT_SetNotNull:
		out.Op = SetNotNull
	case pg.AlterTableType_AT_ValidateConstraint:
		out.Op = ValidateConstraint
	case pg.AlterTableType_AT_DropConstraint:
		out.Op, out.Cascade = DropConstraint, c.GetBehavior() == pg.DropBehavior_DROP_CASCADE
	case pg.AlterTableType_AT_AddConstraint:
		k := c.GetDef().GetConstraint()
		out = AlterCmd{Op: AddOtherConstraint, Name: k.GetConname(), NotValid: k.GetSkipValidation()}
		switch k.GetContype() {
		case pg.ConstrType_CONSTR_CHECK:
			out.Op = AddCheck
		case pg.ConstrType_CONSTR_FOREIGN:
			out.Op, out.RefTable, out.RefBare = AddForeignKey, s.qualify(k.GetPktable()), bare(k.GetPktable())
		case pg.ConstrType_CONSTR_UNIQUE, pg.ConstrType_CONSTR_PRIMARY:
			out.Op, out.UsingIndex = AddUnique, k.GetIndexname() != ""
		}
	}
	return append([]AlterCmd{out}, inline...)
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
