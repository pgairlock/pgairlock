// Package pga006 is lint rule PGA006: Missing lock_timeout before a blocking lock.
package pga006

import (
	"embed"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/pgairlock/pgairlock/pkg/engine/lint"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
)

// ID is the rule id.
const ID = "PGA006"

// DefaultBudgetMS is the stall budget rehearsal applies when none is given
// (rehearse.DefaultBudgetMS; lint does not see the configured budget).
const DefaultBudgetMS = 200

// Fix is the safe alternative reported with each finding. The statement
// waits up to lock_timeout, and so does every query queued behind it, so the
// timeout must stay below the table's stall budget.
const Fix = "add SET lock_timeout = '100ms' (below the table's stall budget, 200 ms by default: queries queued behind the lock wait the whole lock_timeout; SET LOCAL inside a transaction) before the statement and retry on SQLSTATE 55P03"

//go:embed doc.md bad.sql good.sql
var files embed.FS

type rule struct{}

func init() { lint.Register(rule{}) }

func (rule) Version() string { return "2" }

func (rule) ID() string        { return ID }
func (rule) Aliases() []string { return []string{"require-timeout-settings"} }

func (rule) Fixtures() lint.Fixtures {
	read := func(n string) string { b, _ := files.ReadFile(n); return string(b) }
	return lint.Fixtures{Doc: read("doc.md"), Bad: read("bad.sql"), Good: read("good.sql")}
}

func (rule) Check(p plan.Plan) []lint.Finding {
	var out []lint.Finding
	var t timeouts
	for _, s := range p.Statements {
		t.apply(s)
		if len(s.Subjects) == 0 || s.OnlyNewTables() || !blocking(s.Lock) || t.inForce() {
			continue
		}
		out = append(out, lint.At(ID, lint.Error, s, string(s.Lock)+" lock on "+strings.Join(s.Subjects, ", ")+" without a lock_timeout in force").WithFix(Fix))
	}
	return out
}

// blocking reports whether a lock blocks reads or writes of the table, so
// that queries queue behind it while it waits: ACCESS EXCLUSIVE (reads and
// writes), SHARE and SHARE ROW EXCLUSIVE (writes). SHARE UPDATE EXCLUSIVE
// (CREATE INDEX CONCURRENTLY, VALIDATE CONSTRAINT) blocks neither.
func blocking(l plan.Lock) bool {
	return l == plan.LockAccessExclusive || l == plan.LockShare || l == plan.LockShareRowExclusive
}

// timeouts tracks whether a non-zero lock_timeout is in force, statement by
// statement: SET (session), SET LOCAL (until the end of the transaction, and
// nothing outside one), RESET, RESET ALL, a leading BEGIN and a trailing
// COMMIT. Any other transaction control (the plan marks it unknown: COMMIT or
// ROLLBACK in the middle, AND CHAIN, SAVEPOINT, ROLLBACK TO, RELEASE) forgets
// every timeout for the rest of the file.
// Anything uncertain counts as no timeout.
type timeouts struct {
	session, sessionAtBegin bool
	local, localSet         bool
	// lost: transaction control the plan does not model (unknown) appeared;
	// from there on no lock_timeout counts, whatever is SET later.
	lost bool
}

func (t *timeouts) inForce() bool {
	if t.lost {
		return false
	}
	if t.localSet {
		return t.local
	}
	return t.session
}

func (t *timeouts) apply(s plan.Statement) {
	if s.TxBoundary { // the previous transaction ended: its SET LOCAL is gone (review of #283)
		t.localSet = false
	}
	switch {
	case s.Tool && !s.Unknown && (s.Txn == "savepoint" || s.Txn == "release"):
		// The tool's savepoints of a segment that declares them: the plan models
		// them as no-ops on the success path (review of #283).
	case s.Txn != "" && s.Unknown:
		t.lost = true
	case s.Txn == "begin":
		t.sessionAtBegin = t.session
	case s.Txn == "commit":
		t.localSet = false
	case s.Txn == "rollback":
		t.localSet, t.session = false, t.sessionAtBegin
	case s.Txn != "":
		t.lost = true // not modeled (fail safe)
	case s.Set == nil:
	case s.Set.Name == "ALL":
		t.session, t.localSet = false, false
	case s.Set.Name != "lock_timeout":
	case s.Set.Local:
		if s.InTransaction { // outside a transaction SET LOCAL has no effect
			t.local, t.localSet = enabled(s.Set.Value), true
		}
	default:
		t.session, t.localSet = enabled(s.Set.Value), false
	}
}

var duration = regexp.MustCompile(`^([0-9]*\.?[0-9]+)\s*(us|ms|s|min|h|d)?$`)

var unitMS = map[string]float64{"us": 0.001, "": 1, "ms": 1, "s": 1000, "min": 60000, "h": 3600000, "d": 86400000}

// enabled reports whether a lock_timeout value is a timeout of at least 1 ms
// (Postgres rounds to its unit, ms; 0 disables). DEFAULT, RESET and values
// that do not parse count as disabled.
func enabled(v string) bool {
	m := duration.FindStringSubmatch(strings.ToLower(strings.TrimSpace(v)))
	if m == nil {
		return false
	}
	f, err := strconv.ParseFloat(m[1], 64)
	return err == nil && math.Round(f*unitMS[m[2]]) >= 1
}
