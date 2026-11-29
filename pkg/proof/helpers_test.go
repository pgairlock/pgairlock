package proof

import "strings"

func i64(v int64) *int64 { return &v }

// num returns an observation value; NaN and ±Inf give an unusable literal.
func num(v float64) *Number { n := NumberFromFloat(v); return &n }

func sha(c byte) string { return "sha256:" + strings.Repeat(string(c), 64) }

// greenProof returns a minimal proof that must evaluate to green: the
// migration completed, one required write-stall invariant held within budget,
// one catalog attack held.
func greenProof() Proof {
	return Proof{
		Schema:      SchemaProofV1,
		ProofDigest: sha('0'),
		ManifestSHA: sha('1'),
		Label:       Label,
		Change: Change{
			Class: ClassExpand,
			ID:    "CR-1",
			Files: []ChangeFile{{Name: "V2__idx.sql", Transactional: false, SHA: sha('2')}},
			Statements: []Statement{{
				File: "V2__idx.sql", N: 1, SQL: "CREATE INDEX CONCURRENTLY i ON public.t (a)", Lock: "SHARE UPDATE EXCLUSIVE",
				Operation: "create_index_concurrently", Subjects: []string{"public.t"},
				Requires: []string{"write_stall_budget", "ATK-003"},
			}},
		},
		Trials: []Trial{{
			Kind: TrialPerformance, Clone: "pgairlock_clone_1", MigrationCompleted: true,
			WorkloadSHA: sha('3'), OfferedQPS: num(200), CompletedQPS: num(199),
			ObservationIDs: []string{"O-1", "O-2", "O-91", "O-92", "O-93"},
		}},
		Observations: []Observation{
			{ID: "O-1", Type: "probe_stall_ms", Probe: ProbeWrite, Subject: "public.t", Value: num(40),
				ScheduledAt: "2026-11-28T10:00:00Z", StartedAt: "2026-11-28T10:00:00.002Z", SHA: sha('4')},
			{ID: "O-2", Type: "invalid_indexes_after_repair", Subject: "public.t", Value: num(0),
				ScheduledAt: "2026-11-28T10:00:05Z", StartedAt: "2026-11-28T10:00:05Z", SHA: sha('5')},
			// The migration outcome the trial's migration_completed is checked against (3 statements).
			{ID: "O-91", Type: ObsMigrationPlanned, Subject: "V2__idx.sql", Value: num(3),
				ScheduledAt: "2026-11-28T10:00:01Z", StartedAt: "2026-11-28T10:00:01Z", SHA: sha('6')},
			{ID: "O-92", Type: ObsMigrationExecuted, Subject: "V2__idx.sql", Value: num(3),
				ScheduledAt: "2026-11-28T10:00:01Z", StartedAt: "2026-11-28T10:00:01Z", SHA: sha('6')},
			{ID: "O-93", Type: ObsMigrationSQLState, Subject: SQLStateSuccess, Value: num(3),
				ScheduledAt: "2026-11-28T10:00:01Z", StartedAt: "2026-11-28T10:00:01Z", SHA: sha('6')},
		},
		Invariants: []Invariant{
			{ID: "write_stall_budget.public.t", Required: true, BudgetMS: i64(200), Status: StatusHeld, Evidence: []string{"O-1"}},
		},
		Attacks: []Attack{{
			ID: "ATK-003", Origin: OriginCatalog, Params: AttackParams{"cancel_after_ms": 50.0},
			Status: AttackHeld, Invariant: "no_invalid_index.public.t", Evidence: []string{"O-2"},
			Report: "Cancelled the build after 50 ms, expected an invalid index to be detected and repaired, got a valid index.",
		}},
		Verdict:    VerdictGreen,
		Warnings:   []Warning{},
		NotChecked: []NotChecked{},
		AINotes:    []AINote{},
		Runs:       []Run{},
	}
}
