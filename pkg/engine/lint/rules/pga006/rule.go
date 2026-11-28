// Package pga006 is lint rule PGA006: Missing lock_timeout before a blocking lock.
package pga006

import (
	"embed"
	"strings"

	"github.com/pgairlock/pgairlock/pkg/engine/lint"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
)

// ID is the rule id.
const ID = "PGA006"

//go:embed doc.md bad.sql good.sql
var files embed.FS

type rule struct{}

func init() { lint.Register(rule{}) }

func (rule) ID() string        { return ID }
func (rule) Aliases() []string { return []string{"require-timeout-settings"} }

func (rule) Fixtures() lint.Fixtures {
	read := func(n string) string { b, _ := files.ReadFile(n); return string(b) }
	return lint.Fixtures{Doc: read("doc.md"), Bad: read("bad.sql"), Good: read("good.sql")}
}

func (rule) Check(p plan.Plan) []lint.Finding {
	var out []lint.Finding
	set := false
	for _, s := range p.Statements {
		if s.Set != nil && s.Set.Name == "lock_timeout" {
			set = !isZero(s.Set.Value)
			continue
		}
		if len(s.Subjects) == 0 || (s.Lock != plan.LockAccessExclusive && s.Lock != plan.LockShare) || set {
			continue
		}
		out = append(out, lint.At(ID, lint.Error, s, string(s.Lock)+" lock on "+strings.Join(s.Subjects, ", ")+" without a lock_timeout set earlier in the file"))
	}
	return out
}

func isZero(v string) bool {
	v = strings.ToLower(strings.TrimSpace(v))
	switch v {
	case "", "0", "0ms", "0s", "default":
		return true
	}
	return false
}
