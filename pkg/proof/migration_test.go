package proof

import (
	"strings"
	"testing"
)

// migrationObs replaces the trial's migration outcome observations.
func withMigration(p Proof, trial int, planned, executed float64, sqlstate string) Proof {
	isOutcome := func(typ string) bool {
		return typ == ObsMigrationPlanned || typ == ObsMigrationExecuted || typ == ObsMigrationSQLState
	}
	var keep []Observation
	dropped := map[string]bool{}
	for _, o := range p.Observations {
		if isOutcome(o.Type) {
			dropped[o.ID] = true
			continue
		}
		keep = append(keep, o)
	}
	p.Observations = keep
	p.Trials = append([]Trial(nil), p.Trials...)
	ids := []string{}
	for _, id := range p.Trials[trial].ObservationIDs {
		if !dropped[id] {
			ids = append(ids, id)
		}
	}
	add := func(id, typ, subject string, v float64) {
		p.Observations = append(p.Observations, Observation{ID: id, Type: typ, Subject: subject, Value: num(v),
			ScheduledAt: "2026-11-28T10:00:00Z", StartedAt: "2026-11-28T10:00:00Z", SHA: sha('9')})
		ids = append(ids, id)
	}
	if planned >= 0 {
		add("O-81", "migration_statements_planned", "V2__idx.sql", planned)
	}
	if executed >= 0 {
		add("O-82", "migration_statements_executed", "V2__idx.sql", executed)
	}
	if sqlstate != "" {
		add("O-83", "migration_final_sqlstate", sqlstate, executed)
	}
	p.Trials[trial].ObservationIDs = ids
	return p
}

func TestMigrationCompletedIsVerified(t *testing.T) {
	ok := func() Proof { return withMigration(greenProof(), 0, 1, 1, "00000") }
	if v, why := Evaluate(ok()); v != VerdictGreen {
		t.Fatalf("consistent success: %s %v", v, why)
	}
	cases := []struct {
		name   string
		p      Proof
		want   Verdict
		reason string
	}{
		{"completed=true but fewer statements executed", withMigration(greenProof(), 0, 3, 2, "00000"), VerdictRed, "claims the migration completed"},
		{"completed=true but final SQLSTATE is an error", withMigration(greenProof(), 0, 1, 1, "55P03"), VerdictRed, "claims the migration completed"},
		{"completed=true but more statements executed than planned", withMigration(greenProof(), 0, 1, 2, "00000"), VerdictRed, "claims the migration completed"},
		{"completed=false but observations show success", func() Proof {
			p := ok()
			p.Trials[0].MigrationCompleted = false
			return p
		}(), VerdictRed, "claims the migration did not complete"},
		{"completed=false, consistent failure", func() Proof {
			p := withMigration(greenProof(), 0, 2, 0, "42501")
			p.Trials[0].MigrationCompleted = false
			return p
		}(), VerdictRed, "migration did not complete"},
		{"no migration observations", withMigration(greenProof(), 0, -1, -1, ""), VerdictAmber, "migration outcome is not observed"},
		{"sqlstate missing", withMigration(greenProof(), 0, 1, 1, ""), VerdictAmber, "migration outcome is not observed"},
	}
	for _, c := range cases {
		v, why := Evaluate(c.p)
		if v != c.want || !strings.Contains(strings.Join(why, "\n"), c.reason) {
			t.Errorf("%s: %s %v, want %s with %q", c.name, v, why, c.want, c.reason)
		}
	}
	// A failed migration-outcome observation is never read as success.
	p := ok()
	for i := range p.Observations {
		if p.Observations[i].ID == "O-82" {
			p.Observations[i].Value, p.Observations[i].Error = nil, "lost connection"
		}
	}
	if v := ComputeVerdict(p); v == VerdictGreen {
		t.Fatal("an errored executed-count observation must not leave the proof green")
	}
}
