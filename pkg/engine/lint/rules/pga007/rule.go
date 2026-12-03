// Package pga007 is lint rule PGA007: CONCURRENTLY in a transactional file.
package pga007

import (
	"embed"

	"github.com/pgairlock/pgairlock/pkg/engine/lint"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
)

// ID is the rule id.
const ID = "PGA007"

// Safe alternatives reported with the findings.
const (
	FixFile  = "move the statement to its own file whose first line is -- pgairlock:no-transaction"
	FixBegin = "remove the surrounding BEGIN … COMMIT; keep the statement in a -- pgairlock:no-transaction file"
	FixTool  = "run it without BEGIN … COMMIT, " + lint.NoTxFile // through lint.ToolIndexFix
)

//go:embed doc.md bad.sql good.sql
var files embed.FS

type rule struct{}

func init() { lint.Register(rule{}) }

func (rule) Version() string { return "1" }

func (rule) ID() string        { return ID }
func (rule) Aliases() []string { return []string{"ban-concurrent-index-creation-in-transaction"} }

func (rule) Fixtures() lint.Fixtures {
	read := func(n string) string { b, _ := files.ReadFile(n); return string(b) }
	return lint.Fixtures{Doc: read("doc.md"), Bad: read("bad.sql"), Good: read("good.sql")}
}

func (rule) Check(p plan.Plan) []lint.Finding {
	var out []lint.Finding
	for _, s := range p.Statements {
		switch {
		case s.Operation != plan.CreateIndexConcurrently || !s.InTransaction:
		case p.File.Transactional:
			out = append(out, lint.At(ID, lint.Error, s, "CREATE INDEX CONCURRENTLY in a transactional file fails with 25001; add the header -- pgairlock:no-transaction").WithFix(FixFile))
		case p.Script.Tool != "":
			out = append(out, lint.At(ID, lint.Error, s, "CREATE INDEX CONCURRENTLY runs inside a transaction here and fails with 25001").WithFix(lint.ToolIndexFix(p.Script.Tool, FixTool)))
		default:
			out = append(out, lint.At(ID, lint.Error, s, "CREATE INDEX CONCURRENTLY inside an explicit BEGIN fails with 25001; run it outside BEGIN … COMMIT").WithFix(FixBegin))
		}
	}
	return out
}
