package plan

import (
	"maps"
	"slices"
	"strings"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/script"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// Operation is the classified operation of a statement (rehearsal spec, operation table).
type Operation string

const (
	CreateIndex               Operation = "create_index"
	CreateIndexConcurrently   Operation = "create_index_concurrently"
	AddColumnOp               Operation = "add_column" // nullable or with a default
	AddColumnNotNullNoDefault Operation = "add_column_not_null_no_default"
	SetNotNullOp              Operation = "set_not_null"
	AddCheckOp                Operation = "add_check"
	AddCheckNotValid          Operation = "add_check_not_valid"
	AddUniqueOp               Operation = "add_unique"             // UNIQUE / PRIMARY KEY: builds its index
	AddUniqueUsingIndexOp     Operation = "add_unique_using_index" // attaches an existing index
	AddFK                     Operation = "add_fk"
	AddFKNotValid             Operation = "add_fk_not_valid"
	ValidateConstraintOp      Operation = "validate_constraint"
	RenameOp                  Operation = "rename"
	DropColumnOp              Operation = "drop_column"
	DropTableOp               Operation = "drop_table"
	AlterTypeOp               Operation = "alter_type"
	DropIndexOp               Operation = "drop_index"
	DropIndexConcurrentlyOp   Operation = "drop_index_concurrently"
	DropConstraintOp          Operation = "drop_constraint"
	CreateTableOp             Operation = "create_table"
	SetOp                     Operation = "set"
	TransactionOp             Operation = "transaction"
	Unknown                   Operation = "unknown"
)

// Lock is a table lock mode.
type Lock string

const (
	LockNone                 Lock = ""
	LockShareUpdateExclusive Lock = "SHARE UPDATE EXCLUSIVE"
	LockShare                Lock = "SHARE"
	LockShareRowExclusive    Lock = "SHARE ROW EXCLUSIVE"
	LockAccessExclusive      Lock = "ACCESS EXCLUSIVE"
)

var lockRank = map[Lock]int{LockNone: 0, LockShareUpdateExclusive: 1, LockShare: 2, LockShareRowExclusive: 3, LockAccessExclusive: 4}

// Required invariant kinds and attacks.
const (
	ReadStall     = "read_stall_budget"
	WriteStall    = "write_stall_budget"
	RowsPreserved = "rows_preserved"
	DataPreserved = "data_preserved"
	ATK001        = "ATK-001"
	ATK003        = "ATK-003"
	ATK004        = "ATK-004"
	ATK005a       = "ATK-005a"
	ATK005b       = "ATK-005b"
	ATK006        = "ATK-006"
	// Understood is required by every statement the plan does not understand
	// (Statement.Proof). No evidence can satisfy it: undeclared it is
	// unchecked, declared its kind cannot be verified by code. Either way the
	// proof is amber, never green.
	Understood = "statement_understood"
)

// rule is one row of the operation table.
type rule struct {
	lock     Lock
	requires []string
}

var table = map[Operation]rule{
	CreateIndex:               {LockShare, []string{WriteStall, ATK005b, ATK006}},
	CreateIndexConcurrently:   {LockShareUpdateExclusive, []string{WriteStall, ATK003}},
	AddColumnOp:               {LockAccessExclusive, []string{ReadStall, WriteStall, ATK005a, ATK006}},
	AddColumnNotNullNoDefault: {LockAccessExclusive, []string{ReadStall, WriteStall, ATK005a, ATK001, ATK006}},
	SetNotNullOp:              {LockAccessExclusive, []string{ReadStall, WriteStall, ATK005a, ATK001, ATK006}},
	AddCheckOp:                {LockAccessExclusive, []string{ReadStall, WriteStall, ATK005a, ATK006}},
	AddCheckNotValid:          {LockAccessExclusive, []string{ReadStall, WriteStall, ATK005a, ATK006}},
	AddUniqueOp:               {LockAccessExclusive, []string{ReadStall, WriteStall, ATK005a, ATK006}},
	AddUniqueUsingIndexOp:     {LockAccessExclusive, []string{ReadStall, WriteStall, ATK005a, ATK006}},
	AddFK:                     {LockShareRowExclusive, []string{WriteStall, ATK006}},
	AddFKNotValid:             {LockShareRowExclusive, []string{WriteStall, ATK006}},
	ValidateConstraintOp:      {LockShareUpdateExclusive, []string{ReadStall, WriteStall}},
	RenameOp:                  {LockAccessExclusive, []string{ReadStall, WriteStall, ATK005a, ATK001, ATK004, ATK006}},
	DropColumnOp:              {LockAccessExclusive, []string{ReadStall, WriteStall, ATK005a, ATK001, ATK004, ATK006}},
	DropTableOp:               {LockAccessExclusive, []string{ReadStall, WriteStall, ATK005a, ATK001, ATK004, ATK006}},
	AlterTypeOp:               {LockAccessExclusive, []string{ReadStall, WriteStall, ATK005a, ATK001, ATK004, ATK006}},
	DropIndexOp:               {LockAccessExclusive, []string{ReadStall, WriteStall, ATK005a, ATK006}},
	DropIndexConcurrentlyOp:   {LockShareUpdateExclusive, []string{WriteStall}},
	DropConstraintOp:          {LockAccessExclusive, []string{ReadStall, WriteStall, ATK005a, ATK006}},
}

// Statement is a classified statement.
type Statement struct {
	// OneWay marks rename, drop column/table and type changes, even with a down migration.
	OneWay bool
	parse.Statement
	File       string
	Operations []Operation // one per ALTER TABLE subcommand, else one
	Operation  Operation   // Operations joined with "+"
	Lock       Lock        // strongest lock of the statement
	Subjects   []string    // existing tables the statement locks
	Requires   []string    // invariant kinds and attack ids
	NewTable   bool        // the table was created earlier in the same file (nothing to protect)
	Unknown    bool        // the statement is not understood: the proof cannot be green
	// InTransaction reports that the statement runs inside a transaction
	// block: the file's own (a transaction segment), an explicit BEGIN in a
	// no-transaction file, or the implicit transaction of a batch of several
	// statements outside a transaction segment.
	InTransaction bool
	// Tool: the migration tool sends the statement, no migration contains it.
	Tool bool
	// TxBoundary: the transaction of the previous statement ended before this
	// one (the tool committed a transaction segment, or an implicit
	// multi-statement call ended), so transaction-local settings are gone.
	TxBoundary bool `json:"-"`
	// CreatedHere: the Subjects that an unqualified name says were created
	// earlier in the same file. Only lint reads it (OnlyNewTables).
	CreatedHere []string `json:"-"`
}

// Finding is a plan-level problem with the file itself.
type Finding struct {
	Code      string
	Statement int
	Line      int
	Message   string
}

// FileInfo describes the planned file.
type FileInfo struct {
	Name          string
	Transactional bool
	SHA           string
}

// Plan is the classified forward migration. File and Parsed describe a
// single pgairlock file and are empty for a script of other sources.
type Plan struct {
	File       FileInfo
	Parsed     parse.File
	Script     script.Script // what rehearsal executes; Statements follow its order
	Statements []Statement
	Findings   []Finding
}

// Unknown reports whether any statement is not understood.
func (p Plan) Unknown() bool {
	return slices.ContainsFunc(p.Statements, func(s Statement) bool { return s.Unknown })
}

// Subjects returns every existing table the plan touches, in first-seen order.
func (p Plan) Subjects() []string {
	var out []string
	for _, s := range p.Statements {
		for _, t := range s.Subjects {
			if !slices.Contains(out, t) {
				out = append(out, t)
			}
		}
	}
	return out
}

// NewTables returns the tables an understood CREATE TABLE of the file creates
// (not IF NOT EXISTS, not temporary) before any earlier statement names them:
// they do not exist before the file runs, so nothing of them can be measured
// before the migration. A statement whose relation removals the plan does not
// enumerate (invalidatesTables) may remove a pre-migration table under any
// name, so no create after it counts; creates before it still do (their
// success already proved the table did not exist before the file).
func (p Plan) NewTables() []string {
	seen := map[string]bool{}
	var out []string
	invalidated := false
	for _, s := range p.Statements {
		invalidated = invalidated || invalidatesTables(s.Statement)
		ct := s.Create
		if !invalidated && s.Kind == parse.KindCreateTable && ct != nil && !ct.IfNotExists && !ct.Temp && ct.Unsupported == "" && !s.Unknown && !seen[s.Table] {
			out = append(out, s.Table)
		}
		seen[s.Table] = true
		for _, t := range s.Subjects {
			seen[t] = true
		}
		if s.Drop != nil {
			for _, t := range s.Drop.Names {
				seen[t] = true
			}
		}
	}
	return out
}

// Requires reports whether any statement requires req.
func (p Plan) Requires(req string) bool {
	return slices.ContainsFunc(p.Statements, func(s Statement) bool { return slices.Contains(s.Requires, req) })
}

// constraint is a constraint added earlier in the file, for VALIDATE CONSTRAINT.
type constraint struct {
	op  parse.AlterOp
	ref string // add_fk: referenced table
}

// state is what earlier statements of the file established.
type state struct {
	creationUnknown bool                  // unmodeled relation changes defeat all later new-table exemptions
	created         map[string]bool       // tables created (not IF NOT EXISTS) earlier in the file
	constraints     map[string]constraint // table + "\x00" + name -> constraint added earlier
	indexes         map[string]string     // qualified index name -> table, created earlier or given in Options
	searchPath      bool                  // search_path, role or RESET ALL touched: unqualified names are unresolved from here on
	indexesComplete bool                  // indexes held every index of the database (Options.IndexesComplete), still true
	pos             int                   // index of the statement being classified
	later           map[string]laterIndex // index name -> the CREATE INDEX of it in this file (laterIndexes)
	temp            map[string]bool       // relation names of temporary tables: an unqualified one may mean either
	publicPath      bool                  // Options.PublicSearchPath: unqualified names are public
	txnBroken       bool                  // transaction control in the middle of the file: nothing later is known
	// createdUnq: tables created earlier in the file by an unqualified name
	// resolved through a confirmed public search path. The same
	// unqualified name means the same new table while nothing can change
	// what it resolves to (see stableUnqualified).
	createdUnq map[string]bool
}

// Options are facts about the rehearsal environment the plan cannot see.
type Options struct {
	// PublicSearchPath: rehearsal confirmed that current_schemas(false) of
	// the rehearsal role is exactly {public}, so an unqualified name means
	// public.<name>. Without it unqualified names are unresolved (unknown).
	PublicSearchPath bool
	// Indexes (qualified index name -> qualified table) and Constraints
	// (qualified table + "." + name -> referenced table of a foreign key, ""
	// for other kinds) describe objects that exist before the file runs, for
	// example from the old schema dump in pgairlock diff. DROP INDEX and DROP
	// CONSTRAINT are modeled only for objects known here or created earlier
	// in the file: otherwise the locked tables are not known (unknown).
	Indexes     map[string]string
	Constraints map[string]string
	// IndexesComplete: Indexes lists every index of the database before the
	// file runs (read from its catalog), so a name missing from it does not
	// exist. Rehearsal sets it from the clone; lint and plan cannot.
	IndexesComplete bool
}

// laterIndex is a CREATE INDEX of a name in the file: its statement index and
// its resolved table ("" when the file creates the name on two tables).
type laterIndex struct {
	pos   int
	table string
}

// laterIndexes maps each index name the file creates to its table, scanning
// only until something makes later names unresolved (a search_path, role or
// RESET ALL change, or a statement that invalidates what the plan knows about
// tables). Unqualified tables count only with a confirmed public search_path.
func laterIndexes(stmts []slot, o Options) map[string]laterIndex {
	out := map[string]laterIndex{}
	for i, x := range stmts {
		ps := x.Statement.Statement
		if ps.Kind == parse.KindSet && ps.Set != nil {
			switch strings.ToLower(ps.Set.Name) {
			case "search_path", "all", "role", "session_authorization":
				return out
			}
		}
		if invalidatesTables(ps) || ps.Kind == parse.KindTransaction {
			return out
		}
		if ps.Kind != parse.KindIndex || ps.Index == nil || ps.Index.Name == "" || strings.Contains(ps.Index.Name, ".") ||
			ps.Ambiguous != "" || (ps.Unqualified && !o.PublicSearchPath) {
			continue
		}
		schema, _, _ := strings.Cut(ps.Table, ".")
		name := schema + "." + ps.Index.Name
		if prev, seen := out[name]; seen && prev.table != ps.Table {
			out[name] = laterIndex{pos: prev.pos, table: ""}
			continue
		} else if seen {
			continue
		}
		out[name] = laterIndex{pos: i, table: ps.Table}
	}
	return out
}

// Build classifies every statement of the parsed file with no confirmed
// environment: unqualified names are unresolved.
func Build(f parse.File) Plan { return BuildWith(f, Options{}) }

// BuildWith classifies every statement of the parsed file: the file is
// planned as the one-segment script that rehearsal executes (script.FromFile).
func BuildWith(f parse.File, o Options) Plan {
	p := BuildScript(script.FromFile(f), o)
	p.File = FileInfo{Name: f.Name, Transactional: !f.NoTransaction, SHA: proof.FileSHA([]byte(f.Text))}
	p.Parsed = f
	return p
}

// slot is a statement of a script with its place: the segment's transaction
// mode, the batch's issuer, and its position i of last+1 in the segment.
type slot struct {
	script.Statement
	seg      *script.Segment
	tool     bool
	implicit bool // several statements in one call outside a transaction segment: PostgreSQL runs them as one implicit transaction
	batch    int  // position of the batch in the script
	i, last  int
}

func slots(sc script.Script) []slot {
	var out []slot
	batch := 0
	for k := range sc.Segments {
		seg := &sc.Segments[k]
		first := len(out)
		for _, b := range seg.Batches {
			batch++
			for _, ss := range b.Statements {
				out = append(out, slot{Statement: ss, seg: seg, tool: b.Issuer == script.IssuerTool, implicit: !seg.Tx && len(b.Statements) > 1, batch: batch, i: len(out) - first})
			}
		}
		for j := first; j < len(out); j++ {
			out[j].last = len(out) - first - 1
		}
	}
	return out
}

// BuildScript classifies every statement of the script in execution order.
// Each segment commits before the next one starts, so what earlier segments
// established (created tables, indexes, constraints, settings) carries over.
// The tool's BEGIN and COMMIT around a transaction segment, and the tool's
// SAVEPOINT and RELEASE SAVEPOINT in a segment that declares them, are no-ops
// on the success path. Transaction control written in a migration keeps the
// single-file rule, applied per segment: anything else makes the rest unknown.
func BuildScript(sc script.Script, o Options) Plan {
	p := Plan{Script: sc}
	st := state{created: map[string]bool{}, createdUnq: map[string]bool{}, constraints: map[string]constraint{}, indexes: map[string]string{}, temp: map[string]bool{}, publicPath: o.PublicSearchPath}
	for name, table := range o.Indexes {
		st.indexes[name] = table
	}
	for key, ref := range o.Constraints {
		if i := strings.LastIndex(key, "."); i > 0 {
			k := constraint{op: parse.AddOtherConstraint}
			if ref != "" {
				k = constraint{op: parse.AddForeignKey, ref: ref}
			}
			st.constraints[constraintKey(key[:i], key[i+1:])] = k
		}
	}
	all := slots(sc)
	st.later = laterIndexes(all, o)
	st.indexesComplete = o.IndexesComplete
	explicit := false    // inside an explicit BEGIN outside a transaction segment
	onlySettings := true // every statement of the segment so far is SET or RESET
	for n, x := range all {
		if x.i == 0 {
			// A BEGIN left open by the previous segment: the tool's next
			// BEGIN would run inside it, so nothing later is known.
			st.txnBroken = st.txnBroken || explicit
			explicit, onlySettings = false, true
		}
		i, last := x.i, x.last
		ps := x.Statement.Statement
		ps.N = n + 1 // positions are global to the script; lines are the origin's
		ps.Line, ps.EndLine = x.Origin.Line, x.Origin.Line+ps.EndLine-ps.Line
		st.pos = n
		s := classify(ps, &st)
		if invalidatesTables(ps) {
			st.creationUnknown = true
			clear(st.created)
			clear(st.createdUnq)
			clear(st.indexes)
			clear(st.constraints)
			st.indexesComplete = false
		}
		// Only a leading BEGIN (only SET/RESET before it) and a trailing
		// COMMIT are modeled. Any other
		// transaction control (COMMIT or ROLLBACK in the middle, AND CHAIN,
		// SAVEPOINT, ROLLBACK TO, RELEASE, PREPARE …) can undo DDL and
		// settings the plan already counted, so it and every later
		// statement are unknown (fail safe instead of modeling rollback).
		// The tool's own savepoints of a segment that declares them are
		// released on the success path: nothing is undone.
		toolSavepoint := x.tool && x.seg.Tx && x.seg.Savepoints == script.SavepointsPerMigration && (ps.Txn == "savepoint" || ps.Txn == "release")
		if ps.Kind == parse.KindTransaction && !toolSavepoint && !modeledTxn(ps, i, last, onlySettings) {
			st.txnBroken = true
			s.Unknown = true
		}
		onlySettings = onlySettings && ps.Kind == parse.KindSet
		s.File, s.Tool = x.Origin.Path, x.tool
		if n > 0 {
			prev := all[n-1]
			// An implicit call ends its transaction only when no explicit BEGIN
			// inside it is still open (review of #283).
			s.TxBoundary = (prev.seg != x.seg && prev.seg.Tx) || (prev.implicit && prev.batch != x.batch && !explicit)
		}
		s.InTransaction = x.seg.Tx || explicit || x.implicit
		if ps.Kind == parse.KindTransaction && !x.seg.Tx {
			switch ps.Txn {
			case "begin":
				explicit = true
			case "commit", "rollback":
				explicit = ps.Chain // AND CHAIN opens the next transaction at once
			}
		}
		// Only a create the plan understands exempts its table: never a
		// temporary table, an unresolved name or an unsupported form.
		if !st.creationUnknown && ps.Kind == parse.KindCreateTable && ps.Create != nil && !ps.Create.IfNotExists && ps.Create.Unsupported == "" && !s.Unknown {
			st.created[ps.Table] = true
		}
		if !st.creationUnknown && ps.Kind == parse.KindCreateTable && ps.Create != nil && !ps.Create.IfNotExists && ps.Create.Unsupported == "" &&
			!ps.Create.Temp && len(ps.Create.Refs) == 0 && st.stableUnqualified(ps) && !slices.Contains(s.Operations, Unknown) {
			st.createdUnq[ps.Table] = true
		}
		if ps.Kind == parse.KindCreateTable && ps.Create != nil && ps.Create.Temp {
			st.temp[relName(ps.Table)] = true
		}
		// A renamed table no longer has a known identity under either name:
		// the exemption ends for both (fail safe instead of tracking identity).
		if ps.Kind == parse.KindRename && ps.Rename != nil && ps.Rename.Object == "table" {
			// An unresolved name may identify a table in any schema. Its
			// indexes and constraints cannot retain an assumed owner.
			if s.Unknown {
				clear(st.indexes)
				clear(st.constraints)
			}
			schema, _, _ := strings.Cut(ps.Table, ".")
			delete(st.created, ps.Table)
			delete(st.created, schema+"."+ps.Rename.To)
			delete(st.createdUnq, ps.Table)
			delete(st.createdUnq, schema+"."+ps.Rename.To)
			for name, t := range st.indexes { // an index belongs to the table, not to its old name
				if t == ps.Table {
					st.indexes[name] = schema + "." + ps.Rename.To
				}
			}
			moved := map[string]constraint{} // and so does a constraint
			for key, k := range st.constraints {
				if table, name, _ := strings.Cut(key, "\x00"); table == ps.Table {
					delete(st.constraints, key)
					moved[constraintKey(schema+"."+ps.Rename.To, name)] = k
				}
			}
			maps.Copy(st.constraints, moved)
		}
		// A dropped table takes its indexes with it; a statement the plan
		// does not model (SET SCHEMA, …) may move them: their owners are no
		// longer known, so a later DROP INDEX of that name is unknown.
		for name, t := range st.indexes {
			dropped := ps.Kind == parse.KindDrop && ps.Drop != nil && ps.Drop.Object == "table" && slices.Contains(ps.Drop.Names, t)
			if dropped || ps.Kind == parse.KindOther || ps.Kind == parse.KindUnknown {
				delete(st.indexes, name)
			}
		}
		// An unqualified name of a dropped table, or after a statement the plan
		// does not model (SET SCHEMA, …), may resolve to another table.
		for name := range st.createdUnq {
			dropped := ps.Kind == parse.KindDrop && ps.Drop != nil && ps.Drop.Object == "table" && slices.Contains(ps.Drop.Names, name)
			if dropped || ps.Kind == parse.KindOther || ps.Kind == parse.KindUnknown {
				delete(st.createdUnq, name)
			}
		}
		// The same holds for constraints; a created table (even IF NOT
		// EXISTS) also forgets the old ones before registering its own.
		for key := range st.constraints {
			table, _, _ := strings.Cut(key, "\x00")
			gone := ps.Kind == parse.KindDrop && ps.Drop != nil && ps.Drop.Object == "table" && slices.Contains(ps.Drop.Names, table)
			if gone || (ps.Kind == parse.KindCreateTable && ps.Table == table) || ps.Kind == parse.KindOther || ps.Kind == parse.KindUnknown {
				delete(st.constraints, key)
			}
		}
		if ct := ps.Create; ps.Kind == parse.KindCreateTable && ct != nil && !ct.IfNotExists && !s.Unknown {
			for _, c := range ct.Constraints {
				st.constraints[constraintKey(ps.Table, c.Name)] = constraint{op: c.Op, ref: c.RefTable}
			}
		}
		if (s.Operation == CreateIndexConcurrently || s.Operation == DropIndexConcurrentlyOp) && s.InTransaction {
			verb := "CREATE"
			if s.Operation == DropIndexConcurrentlyOp {
				verb = "DROP"
			}
			msg := verb + " INDEX CONCURRENTLY cannot run inside a transaction; add the header " + parse.NoTransactionHeader
			switch {
			case x.seg.Tx:
			case explicit:
				msg = verb + " INDEX CONCURRENTLY cannot run inside the explicit transaction opened by BEGIN; run it outside BEGIN … COMMIT"
			default:
				msg = verb + " INDEX CONCURRENTLY cannot run inside the implicit transaction of a call with several statements; send it in a call of its own"
			}
			p.Findings = append(p.Findings, Finding{Code: "concurrently_in_transaction", Statement: s.N, Line: s.Line, Message: msg})
		}
		p.Statements = append(p.Statements, s)
	}
	markCreatedHere(p.Statements)
	return p
}

// invalidatesTables covers statements whose relation removals/moves are not
// enumerated by the parser. Later creates may recreate pre-migration tables.
func invalidatesTables(ps parse.Statement) bool {
	return ps.Kind == parse.KindOther || ps.Kind == parse.KindUnknown ||
		(ps.Kind == parse.KindDrop && ps.Drop != nil && (ps.Drop.Object == "other" || ps.Drop.Cascade))
}

func constraintKey(table, name string) string { return table + "\x00" + name }

func classify(ps parse.Statement, st *state) Statement {
	s := Statement{Statement: ps, OneWay: ps.Kind == parse.KindRename}
	var subjects []string
	unresolved, dml := false, false
	switch ps.Kind {
	case parse.KindIndex:
		op := CreateIndex
		if ps.Index.Concurrent {
			op = CreateIndexConcurrently
		}
		s.Operations, subjects = []Operation{op}, []string{ps.Table}

	case parse.KindAlterTable:
		subjects = []string{ps.Table}
		for _, c := range ps.Alter {
			op := alterOp(c) // an inline constraint of an added column is its own entry
			ref := c.RefTable
			if c.Op == parse.ValidateConstraint || c.Op == parse.DropConstraint {
				k, ok := st.constraints[constraintKey(ps.Table, c.Name)]
				switch {
				case !ok || c.Cascade: // CASCADE also drops dependent objects of other tables
					unresolved = true // its kind, and so its locks, are not known
				case k.op == parse.AddForeignKey:
					ref = k.ref
				}
			}
			s.Operations = append(s.Operations, op)
			if ref != "" && !slices.Contains(subjects, ref) {
				subjects = append(subjects, ref)
			}
		}
		for _, c := range ps.Alter {
			if (c.Op == parse.AddForeignKey || c.Op == parse.AddCheck || c.Op == parse.AddUnique || c.Op == parse.AddOtherConstraint) && c.Name != "" {
				st.constraints[constraintKey(ps.Table, c.Name)] = constraint{op: c.Op, ref: c.RefTable}
			}
		}
	case parse.KindRename:
		if ps.Rename.Object == "table" || ps.Rename.Object == "column" {
			s.Operations, subjects = []Operation{RenameOp}, []string{ps.Table}
		} else {
			s.Operations = []Operation{Unknown}
		}
	case parse.KindDrop:
		switch ps.Drop.Object {
		case "table":
			s.Operations, subjects = []Operation{DropTableOp}, ps.Drop.Names
		case "index":
			op := DropIndexOp
			if ps.Drop.Concurrent {
				op = DropIndexConcurrentlyOp
			}
			s.Operations = []Operation{op}
			for _, n := range ps.Drop.Names {
				t, ok := st.indexes[n]
				// DROP INDEX … IF EXISTS of a name the catalog confirms absent and
				// the file creates later (the re-runnable drop-first form) can
				// only drop that index on a re-run.
				if l, found := st.later[n]; !ok && st.indexesComplete && ps.Drop.IfExists && found && l.pos > st.pos && l.table != "" {
					t, ok = l.table, true
				}
				if !ok {
					s.Operations = []Operation{Unknown}
					break
				}
				if !slices.Contains(subjects, t) {
					subjects = append(subjects, t)
				}
			}
			unresolved = unresolved || ps.Drop.Cascade // CASCADE also drops dependent constraints
			for _, n := range ps.Drop.Names {
				delete(st.indexes, n) // a dropped name has no owner until a create establishes one
			}
		default:
			s.Operations = []Operation{Unknown}
		}
	case parse.KindSet:
		s.Operations = []Operation{SetOp}
		// Any search_path change (SET, SET LOCAL, RESET, TO DEFAULT) leaves
		// later unqualified names unresolved for the rest of the file: RESET
		// and ROLLBACK restore values the plan cannot know (fail safe).
		// RESET ALL, SET/RESET ROLE and SET/RESET SESSION AUTHORIZATION can
		// change the effective path too ("$user" is the new role's schema).
		switch strings.ToLower(ps.Set.Name) {
		case "search_path", "all", "role", "session_authorization":
			st.searchPath = true
		}
	case parse.KindTransaction:
		s.Operations = []Operation{TransactionOp}
	case parse.KindCreateTable:
		s.Operations = []Operation{CreateTableOp}
		if ct := ps.Create; ct != nil {
			if ct.Unsupported != "" {
				s.Operations = append(s.Operations, Unknown)
			}
			if len(ct.Refs) > 0 { // a foreign key locks each referenced table
				s.Operations = append(s.Operations, AddFK)
				subjects = append(subjects, ct.Refs...)
			}
		}
	case parse.KindDML:
		// A DELETE or UPDATE changes its table's rows: the correctness trial
		// measures that table, so lost or changed data is red unless declared.
		// The statement stays unknown (amber, never green): cascades and
		// triggers may reach tables the plan does not see.
		s.Operations, subjects, dml = []Operation{Unknown}, []string{ps.Table}, true
	default:
		s.Operations = []Operation{Unknown}
	}

	// An unqualified name is public only with a confirmed {public}
	// search_path that the file has not touched since.
	if ps.Ambiguous != "" || st.txnBroken || (ps.Unqualified && (!st.publicPath || st.searchPath)) {
		unresolved = true
	}
	// pg_temp is searched first: after a temporary table of a name, an
	// unqualified reference to that name may mean the temporary table.
	if ps.Unqualified && len(st.temp) > 0 {
		for _, n := range append([]string{ps.Table}, subjects...) {
			if st.temp[relName(n)] {
				unresolved = true
			}
		}
	}
	// Only a resolved, successful create establishes ownership. IF NOT
	// EXISTS and duplicate names must preserve any already known owner.
	if ps.Kind == parse.KindIndex && !unresolved && ps.Index.Name != "" && !ps.Index.IfNotExists {
		schema, _, _ := strings.Cut(ps.Table, ".")
		name := schema + "." + ps.Index.Name
		if _, exists := st.indexes[name]; !exists && !strings.Contains(ps.Index.Name, ".") {
			st.indexes[name] = ps.Table
		}
	}
	// Index rename changes the registry key, not the owning table. Keep
	// unsupported rename locking unknown, but transfer only resolved facts.
	if ps.Kind == parse.KindRename && ps.Rename.Object == "index" {
		schema, _, _ := strings.Cut(ps.Table, ".")
		to := schema + "." + ps.Rename.To
		owner, known := st.indexes[ps.Table]
		_, collision := st.indexes[to]
		delete(st.indexes, ps.Table)
		delete(st.indexes, to)
		if known && !unresolved && !collision && !strings.Contains(ps.Rename.To, ".") {
			st.indexes[to] = owner
		}
	}
	var names []string
	for _, op := range s.Operations {
		names = append(names, string(op))
		if op == RenameOp || op == DropColumnOp || op == DropTableOp || op == AlterTypeOp {
			s.OneWay = true
		}
		if op == Unknown {
			s.Unknown = true
		}
		r := table[op]
		if lockRank[r.lock] > lockRank[s.Lock] {
			s.Lock = r.lock
		}
		for _, q := range r.requires {
			if !slices.Contains(s.Requires, q) {
				s.Requires = append(s.Requires, q)
			}
		}
	}
	s.Operation = Operation(strings.Join(names, "+"))
	if unresolved {
		s.Unknown = true
	}

	for _, t := range subjects {
		if st.created[t] && !s.Unknown {
			continue
		}
		s.Subjects = append(s.Subjects, t)
	}
	// Cross-check against the parse tree: a table the statement locks that is
	// neither a subject nor created earlier in the file would be locked
	// without a probe series or a budget. Fail closed (unknown, never green).
	for _, t := range lockedByParse(ps) {
		if !st.created[t] && !slices.Contains(s.Subjects, t) {
			s.Unknown = true
		}
	}
	// NewTable: every subject was created earlier in this file. An
	// unqualified name only receives an exemption with a confirmed public
	// path and while nothing could change what the name means.
	s.NewTable = len(subjects) > 0 && len(s.Subjects) == 0
	if !s.NewTable && ps.Kind != parse.KindDML && len(subjects) == 1 && subjects[0] == ps.Table &&
		st.createdUnq[ps.Table] && st.stableUnqualified(ps) && !slices.Contains(s.Operations, Unknown) {
		s.NewTable = true
	}
	if len(s.Subjects) == 0 {
		s.Requires = nil
	} else if len(s.Requires) > 0 || dml {
		s.Requires = append(s.Requires, RowsPreserved, DataPreserved)
	}
	return s
}

// lockedByParse lists the tables the parse tree names as locked by an index
// build, an ALTER TABLE (and each referenced table of its foreign keys) or a
// CREATE TABLE's foreign keys, independently of the subjects classify builds.
func lockedByParse(ps parse.Statement) []string {
	switch ps.Kind {
	case parse.KindIndex:
		return []string{ps.Table}
	case parse.KindAlterTable:
		out := []string{ps.Table}
		for _, c := range ps.Alter {
			if c.RefTable != "" {
				out = append(out, c.RefTable)
			}
		}
		return out
	case parse.KindCreateTable:
		if ps.Create != nil {
			return ps.Create.Refs
		}
	}
	return nil
}

// stableUnqualified reports that the statement names its table without a
// schema, the effective path is confirmed to be exactly {public}, and
// nothing earlier in the file can change what that name resolves
// to: search_path, role and transaction control untouched, no temporary
// table of the name (pg_temp is searched first) and not a pg_ name (pg_catalog
// is searched before the path).
func (st *state) stableUnqualified(ps parse.Statement) bool {
	name := relName(ps.Table)
	return st.publicPath && ps.Unqualified && ps.Ambiguous == "" && !st.searchPath && !st.txnBroken && !st.temp[name] && !strings.HasPrefix(name, "pg_")
}

// modeledTxn reports whether a transaction statement is one the plan models,
// without AND CHAIN: the leading BEGIN (the first transaction control, with
// only SET/RESET before it, whose session settings stay in force for the
// transaction) or COMMIT as the last statement.
func modeledTxn(ps parse.Statement, i, last int, onlySettings bool) bool {
	return !ps.Chain && ((ps.Txn == "begin" && onlySettings) || (ps.Txn == "commit" && i == last))
}

// relName is the relation name of a qualified schema.relname.
func relName(q string) string {
	if i := strings.LastIndex(q, "."); i >= 0 {
		return q[i+1:]
	}
	return q
}

func alterOp(c parse.AlterCmd) Operation {
	switch c.Op {
	case parse.AddColumn:
		if c.NotNull && !c.HasDefault {
			return AddColumnNotNullNoDefault
		}
		return AddColumnOp
	case parse.SetNotNull:
		return SetNotNullOp
	case parse.AddCheck:
		if c.NotValid {
			return AddCheckNotValid
		}
		return AddCheckOp
	case parse.AddForeignKey:
		if c.NotValid {
			return AddFKNotValid
		}
		return AddFK
	case parse.AddUnique:
		if c.UsingIndex {
			return AddUniqueUsingIndexOp
		}
		return AddUniqueOp
	case parse.ValidateConstraint:
		return ValidateConstraintOp
	case parse.DropColumn:
		return DropColumnOp
	case parse.DropConstraint:
		return DropConstraintOp
	case parse.AlterType:
		return AlterTypeOp
	}
	return Unknown
}

// Proof converts the statement to the proof contract. A statement the plan
// does not understand keeps that in the contract: its operation is unknown and
// it requires Understood, which no evidence satisfies, so the proof cannot be
// green whatever was measured.
func (s Statement) Proof() proof.Statement {
	lock := string(s.Lock)
	switch {
	case s.Unknown:
		lock = "UNKNOWN"
	case lock == "":
		lock = "NONE"
	}
	op := strings.ReplaceAll(string(s.Operation), "+", "_and_") // schema: ^[a-z][a-z0-9_]*$
	ps := proof.Statement{OneWay: s.OneWay, File: s.File, N: s.N, SQL: s.SQL, Lock: lock, Operation: op,
		Subjects: slices.Clone(s.Subjects), Requires: slices.Clone(s.Requires)}
	if s.Unknown {
		ps.Operation = string(Unknown)
		if !slices.Contains(ps.Requires, Understood) {
			ps.Requires = append(ps.Requires, Understood)
		}
	}
	return ps
}
