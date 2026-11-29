package policy

import "time"

// RunLimits caps the rehearsals one agent:propose token may run: at most
// Concurrent at once and PerHour started within the last hour (issue #33).
type RunLimits struct {
	Concurrent int
	PerHour    int
}

// DefaultRunLimits are the per-token limits the app enforces unless configured otherwise.
var DefaultRunLimits = RunLimits{Concurrent: 1, PerHour: 20}

// RunWindow is the window PerHour counts over.
const RunWindow = time.Hour

// RunAbandonedAfter is how long an unfinished run holds a concurrency slot:
// a run left unfinished by a crashed process stops blocking its token then.
const RunAbandonedAfter = 30 * time.Minute

// CheckRunLimits refuses a new run when the token already has running runs
// at the concurrency cap (run_concurrency_limit) or started lastHour runs at
// the hourly cap (run_hourly_limit).
func CheckRunLimits(running, lastHour int, l RunLimits) error {
	if running >= l.Concurrent {
		return Refuse(CodeRunConcurrencyLimit)
	}
	if lastHour >= l.PerHour {
		return Refuse(CodeRunHourlyLimit)
	}
	return nil
}
