// Package pga007 is lint rule PGA007: CONCURRENTLY in a transactional file.
package pga007

import (
	"embed"

	"github.com/pgairlock/pgairlock/pkg/engine/lint"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
)

// ID is the rule id.
const ID = "PGA007"

//go:embed doc.md bad.sql good.sql
var files embed.FS

type rule struct{}

func init() { lint.Register(rule{}) }

func (rule) ID() string        { return ID }
func (rule) Aliases() []string { return []string{"ban-concurrent-index-creation-in-transaction"} }

func (rule) Fixtures() lint.Fixtures {
	read := func(n string) string { b, _ := files.ReadFile(n); return string(b) }
	return lint.Fixtures{Doc: read("doc.md"), Bad: read("bad.sql"), Good: read("good.sql")}
}

func (rule) Check(p plan.Plan) []lint.Finding {
	var out []lint.Finding
	if !p.File.Transactional {
		return nil
	}
	for _, s := range p.Statements {
		if s.Operation == plan.CreateIndexConcurrently {
			out = append(out, lint.At(ID, lint.Error, s, "CREATE INDEX CONCURRENTLY in a transactional file fails with 25001; add the header -- pgairlock:no-transaction"))
		}
	}
	return out
}
