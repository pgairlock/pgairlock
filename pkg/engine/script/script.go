// Package script is the execution script the engine plans and rehearses
// (migration sources spec, "Execution script"): ordered segments, each one
// transaction or none, made of batches, each batch one simple-protocol call,
// with every statement mapped back to the file and line it came from.
//
// A single pgairlock file is a one-segment script (FromFile). Adapters that
// read other tools' layouts build multi-segment scripts.
package script

import (
	"errors"
	"fmt"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
)

// Issuer says who sends a batch.
type Issuer string

const (
	IssuerMigration Issuer = "migration" // SQL written in a migration
	IssuerTool      Issuer = "tool"      // SQL the migration runner itself sends (SET, SAVEPOINT, bookkeeping)
)

// Savepoints is the savepoint mode of a transaction segment.
type Savepoints string

const (
	SavepointsNone         Savepoints = ""              // none (the zero value)
	SavepointsPerMigration Savepoints = "per_migration" // the tool sends SAVEPOINT / RELEASE SAVEPOINT around each migration
)

// Origin is where a statement was written.
type Origin struct {
	Path      string
	Line      int // first line of the statement in Path
	Migration string
}

// Statement is one statement of a batch. Its Line and EndLine are lines of
// the batch text (Batch.SQL); Origin.Line is the line in the source file.
type Statement struct {
	parse.Statement
	Origin Origin
}

// Comment is a SQL comment of a migration file (Origin.Line is the line it
// starts on). Comments are never sent; lint reads its directives from them.
type Comment struct {
	Text   string
	Origin Origin
}

// Comments returns the comments of f, whose text starts at line of its file.
func Comments(f parse.File, migration string, line int) []Comment {
	var out []Comment
	for _, c := range f.Comments {
		out = append(out, Comment{Text: c.Text, Origin: Origin{Path: f.Name, Line: line + c.Line - 1, Migration: migration}})
	}
	return out
}

// Batch is exactly one simple-protocol call: SQL is the text sent, the
// statements are what it contains, in order.
type Batch struct {
	Issuer     Issuer
	SQL        string
	Statements []Statement
}

// Segment is a run of batches; Tx: the tool sends BEGIN before them and
// COMMIT after them.
type Segment struct {
	Tx         bool
	Savepoints Savepoints
	Batches    []Batch
	Comments   []Comment // of the segment's migration files
}

// Script is the ordered segments of a change. Each segment commits before
// the next starts.
type Script struct {
	Tool     string // the migration tool that runs it; empty for a pgairlock file
	Segments []Segment
}

// FromFile turns a pgairlock file into the one-segment script that runs it
// exactly as the engine always has: a transactional file is one transaction
// segment with one batch of the whole file text, a no-transaction file one
// segment without a transaction and one batch per statement.
func FromFile(f parse.File) Script {
	origin := func(s parse.Statement) Statement {
		return Statement{Statement: s, Origin: Origin{Path: f.Name, Line: s.Line, Migration: f.Name}}
	}
	if !f.NoTransaction {
		seg := Segment{Tx: true, Comments: Comments(f, f.Name, 1)}
		if len(f.Statements) > 0 { // an empty or comment-only file is BEGIN and COMMIT, as before (review of #283)
			b := Batch{Issuer: IssuerMigration, SQL: f.Text}
			for _, s := range f.Statements {
				b.Statements = append(b.Statements, origin(s))
			}
			seg.Batches = []Batch{b}
		}
		return Script{Segments: []Segment{seg}}
	}
	seg := Segment{Comments: Comments(f, f.Name, 1)}
	for _, s := range f.Statements {
		seg.Batches = append(seg.Batches, Batch{Issuer: IssuerMigration, SQL: s.SQL, Statements: []Statement{origin(s)}})
	}
	return Script{Segments: []Segment{seg}}
}

// Parse builds one batch from text written at line of path (1 for the start
// of the file): the batch sends text as is, its statements carry their origin.
func Parse(issuer Issuer, path, migration string, line int, text string) Batch {
	f := parse.ParseFile(path, text)
	b := Batch{Issuer: issuer, SQL: f.Text}
	for _, s := range f.Statements {
		b.Statements = append(b.Statements, Statement{Statement: s, Origin: Origin{Path: path, Line: line + s.Line - 1, Migration: migration}})
	}
	return b
}

// Statements returns every statement of the script in execution order.
func (sc Script) Statements() []Statement {
	var out []Statement
	for _, seg := range sc.Segments {
		for _, b := range seg.Batches {
			out = append(out, b.Statements...)
		}
	}
	return out
}

// Validate rejects a script the engine cannot run as declared.
func (sc Script) Validate() error {
	var errs []error
	for i, seg := range sc.Segments {
		switch seg.Savepoints {
		case SavepointsNone:
		case SavepointsPerMigration:
			if !seg.Tx {
				errs = append(errs, fmt.Errorf("segment %d: savepoints need a transaction segment", i+1))
			}
		default:
			errs = append(errs, fmt.Errorf("segment %d: unknown savepoint mode %q", i+1, seg.Savepoints))
		}
		for j, b := range seg.Batches {
			if b.Issuer != IssuerMigration && b.Issuer != IssuerTool {
				errs = append(errs, fmt.Errorf("segment %d batch %d: unknown issuer %q", i+1, j+1, b.Issuer))
			}
			if len(b.Statements) == 0 {
				errs = append(errs, fmt.Errorf("segment %d batch %d: no statement", i+1, j+1))
			}
		}
	}
	return errors.Join(errs...)
}
