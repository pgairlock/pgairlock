// Package source turns a migration tool's on-disk layout into the execution
// script the engine plans and rehearses (migration sources spec): the
// segments and batches the tool would run, with every statement mapped back to
// its file and line, plus the facts that decide those semantics.
//
// An adapter fails closed: whatever it cannot establish exactly is a
// *SemanticsError naming the file and the reason, never a guess.
package source

import (
	"errors"
	"fmt"
	"strings"

	"github.com/pgairlock/pgairlock/pkg/engine/script"
)

// Adapter reads one tool's migrations.
type Adapter interface {
	// Tool is the adapter name used by --from (for example "flyway").
	Tool() string
	// Load reads the migrations under opts.Dir and returns the script of the
	// pending ones and the source metadata, or a *SemanticsError.
	Load(opts Options) (Result, error)
}

// Options are the inputs every adapter takes.
type Options struct {
	Dir         string  // migrations project directory
	ConfigFile  string  // tool config file; empty: the adapter's default inside Dir
	ToolVersion string  // version of the tool, as declared by the user (--tool-version)
	Pending     Pending // which migrations to include

	// PrismaParse declares how Prisma's SQL parser treats files outside the
	// prisma adapter's support boundary (--prisma-parse); empty: undeclared.
	PrismaParse PrismaParse
}

// PrismaParse is the declared outcome of Prisma's SQL parser (sqlparser) on a
// file pgairlock cannot show it parses: "split" (one call per statement) or
// "whole" (the parser fails and the file is one call).
type PrismaParse string

const (
	PrismaParseSplit PrismaParse = "split"
	PrismaParseWhole PrismaParse = "whole"
)

// ParsePrismaParse parses "", "split" or "whole".
func ParsePrismaParse(s string) (PrismaParse, error) {
	switch p := PrismaParse(s); p {
	case "", PrismaParseSplit, PrismaParseWhole:
		return p, nil
	}
	return "", fmt.Errorf("prisma-parse %q: want split or whole", s)
}

// Pending selects the migrations to include. The zero value is "all".
type Pending struct {
	After string // include only migrations after this id (empty: all)

	// History selects the migrations the tool's history table does not
	// record as applied (--pending history), by the tool's own rules. The
	// adapter stays pure: the caller reads the table named by the adapter's
	// HistoryTable and passes it as Applied; Load fails without it.
	History bool
	Applied *History
}

// ParsePending parses "all", "after:<id>" or "history".
func ParsePending(s string) (Pending, error) {
	switch {
	case s == "" || s == "all":
		return Pending{}, nil
	case s == "history":
		return Pending{History: true}, nil
	case strings.HasPrefix(s, "after:") && len(s) > len("after:"):
		return Pending{After: strings.TrimPrefix(s, "after:")}, nil
	}
	return Pending{}, fmt.Errorf("pending %q: want all, after:<id> or history", s)
}

// HistorySource is implemented by the adapters that support --pending history.
type HistorySource interface {
	// HistoryTable names the history table the tool keeps for the project
	// under opts.Dir, or returns a *SemanticsError.
	HistoryTable(opts Options) (HistoryTable, error)
}

// HistoryTable locates a tool's history table.
type HistoryTable struct {
	Tool   string // the adapter name; decides the columns read
	Schema string
	Table  string
}

// String is the qualified name as recorded in the source config.
func (h HistoryTable) String() string { return h.Schema + "." + h.Table }

// History is a tool's history table as read, in the tool's own terms.
type History struct {
	Table   HistoryTable
	Missing bool // the table does not exist: nothing is applied
	// NonEmptySchema: with Missing, the history table's schema already holds
	// objects (Flyway refuses such a database unless it is baselined).
	NonEmptySchema bool
	Flyway         []FlywayApplied
	// Others are other tables that look like the tool's history table, as
	// schema.table (Prisma and Drizzle let the project move theirs, where
	// pgairlock cannot read it): the adapter refuses rather than pick one.
	Others  []string
	Prisma  []PrismaApplied
	Drizzle []*int64 // created_at of every row (nil: null)
}

// PrismaApplied is one row of _prisma_migrations.
type PrismaApplied struct {
	Name                 string
	Finished, RolledBack bool // finished_at, rolled_back_at are set
}

// CheckHistory refuses a history that was not read or is ambiguous.
func CheckHistory(h *History) error {
	if h == nil {
		return Errorf("", 0, "--pending history: the history was not read (internal error: no history supplied)")
	}
	if len(h.Others) > 0 {
		return Errorf("", 0, "--pending history reads %s, but the database also has %s, which looks like this tool's history table; "+
			"pgairlock cannot tell which one this project uses: select with all or after:<id>", h.Table, strings.Join(h.Others, ", "))
	}
	return nil
}

// FlywayApplied is one row of flyway_schema_history.
type FlywayApplied struct {
	InstalledRank int
	Version       string // empty for a repeatable migration
	Description   string
	Type          string // SQL, BASELINE, …
	Script        string
	Checksum      *int32
	Success       bool
}

// Result is what an adapter produces.
type Result struct {
	Script script.Script
	Source Source
}

// Source is the metadata that decides the script's semantics (spec,
// "Execution script": source).
type Source struct {
	Tool          string
	ToolVersion   string
	VersionSource string            // where ToolVersion came from: "flag", a lockfile path, …
	Driver        string            // empty when the tool has no driver choice
	Config        map[string]string // resolved options that affect semantics
	Files         []File            // every file read, sorted by path
	Pending       []string          // migration ids in execution order
	Facts         []Fact            // semantics pgairlock does not reproduce or that were declared

	// Warnings tell the user about the selection without changing how the script
	// runs (a migration the tool silently skips). They become the proof's
	// warnings: they never change the verdict and script_sha does not cover them.
	Warnings []string
}

// File is one file read by the adapter.
type File struct {
	Path   string // slash-separated, relative to Options.Dir
	SHA256 string // hex
}

// FactKind says why a fact is not established by the rehearsal.
type FactKind string

const (
	// FactUnreproduced: pgairlock knows the tool does this and does not
	// reproduce it (for example Flyway's lock transaction on a second
	// connection). It caps the verdict at amber.
	FactUnreproduced FactKind = "unreproduced"
	// FactDeclared: the user declared a fact pgairlock cannot read. It caps
	// the verdict at amber.
	FactDeclared FactKind = "declared"
)

// Fact is a semantic fact recorded in the source metadata.
type Fact struct {
	Kind      FactKind
	Name      string // stable identifier, for example "flyway.postgresql.transactional.lock"
	Migration string // migration id it applies to; empty for the whole run
	Path      string
	Detail    string
}

// SemanticsError: the adapter cannot establish how the tool would run a file.
type SemanticsError struct {
	Path   string // slash-separated, relative to Options.Dir; empty for the whole project
	Line   int    // 0 when not tied to a line
	Reason string
}

func (e *SemanticsError) Error() string {
	switch {
	case e.Path == "":
		return "cannot establish migration semantics: " + e.Reason
	case e.Line > 0:
		return fmt.Sprintf("%s:%d: cannot establish migration semantics: %s", e.Path, e.Line, e.Reason)
	}
	return fmt.Sprintf("%s: cannot establish migration semantics: %s", e.Path, e.Reason)
}

// Errorf returns a *SemanticsError.
func Errorf(path string, line int, format string, args ...any) error {
	return &SemanticsError{Path: path, Line: line, Reason: fmt.Sprintf(format, args...)}
}

// AsSemantics reports whether err is (or wraps) a *SemanticsError.
func AsSemantics(err error) (*SemanticsError, bool) {
	var se *SemanticsError
	ok := errors.As(err, &se)
	return se, ok
}
