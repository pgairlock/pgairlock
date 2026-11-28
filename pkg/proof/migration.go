package proof

import "fmt"

// Migration outcome observation types. Every trial cites one of each:
//   - migration_statements_planned: value = statements the engine planned to send;
//   - migration_statements_executed: value = statements that completed;
//   - migration_final_sqlstate: subject = the final SQLSTATE ("00000" on success),
//     value = the number of the last statement attempted.
const (
	ObsMigrationPlanned  = "migration_statements_planned"
	ObsMigrationExecuted = "migration_statements_executed"
	ObsMigrationSQLState = "migration_final_sqlstate"
	SQLStateSuccess      = "00000"
)

// migrationOutcome verifies a trial's migration_completed against its
// migration outcome observations instead of trusting the flag:
//   - completed=true requires executed == planned and final SQLSTATE 00000, else red;
//   - completed=false with observations that show success is a contradiction, red;
//   - a missing, repeated, failed or unusable outcome observation is amber.
func migrationOutcome(i int, t Trial, obs map[string]Observation) (red, amber []string) {
	label := fmt.Sprintf("trial %d (%s)", i+1, t.Kind)
	found := map[string][]Observation{}
	for _, id := range t.ObservationIDs {
		o, ok := obs[id]
		if !ok {
			continue
		}
		switch o.Type {
		case ObsMigrationPlanned, ObsMigrationExecuted, ObsMigrationSQLState:
			found[o.Type] = append(found[o.Type], o)
		}
	}
	var planned, executed decimal
	var plannedText, executedText, state string
	for _, typ := range []string{ObsMigrationPlanned, ObsMigrationExecuted, ObsMigrationSQLState} {
		list := found[typ]
		if len(list) != 1 {
			return nil, []string{fmt.Sprintf("%s: migration outcome is not observed (want exactly one %s, got %d)", label, typ, len(list))}
		}
		o := list[0]
		v, usable := measure(o)
		if o.Error != "" || !usable || o.LowerBound {
			return nil, []string{fmt.Sprintf("%s: migration outcome is not observed (%s %s is failed or unusable)", label, typ, o.ID)}
		}
		switch typ {
		case ObsMigrationPlanned:
			planned, plannedText = v, o.Value.String()
		case ObsMigrationExecuted:
			executed, executedText = v, o.Value.String()
		case ObsMigrationSQLState:
			state = o.Subject
		}
	}
	success := planned.Cmp(executed) == 0 && state == SQLStateSuccess
	switch {
	case t.MigrationCompleted && !success:
		red = append(red, fmt.Sprintf("%s claims the migration completed, but %s of %s statements executed and the final SQLSTATE is %s",
			label, executedText, plannedText, state))
	case !t.MigrationCompleted && success:
		red = append(red, fmt.Sprintf("%s claims the migration did not complete, but all %s statements executed with SQLSTATE 00000",
			label, plannedText))
	}
	return red, nil
}
