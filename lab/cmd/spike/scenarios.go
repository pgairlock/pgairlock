package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Step is one migration statement as executed by the spike.
type Step struct {
	SQL        string  `json:"sql"`
	DurationMs float64 `json:"duration_ms"`
	SQLState   string  `json:"sqlstate,omitempty"`
	Error      string  `json:"error,omitempty"`
}

// Sync records how a convoy scenario was synchronized.
type Sync struct {
	LockWaitObserved   bool    `json:"lock_wait_observed"`
	LockWaitObservedMs float64 `json:"lock_wait_observed_after_ms"` // since the DDL was sent
	HoldMs             float64 `json:"hold_ms"`                     // how long session H held its transaction
}

// env is what a scenario gets: a config for the clone and an observer on the admin database.
type env struct {
	cfg      *pgx.ConnConfig
	observer *pgx.Conn
	hold     time.Duration
}

// Expect is what a valid run of a scenario looks like.
type Expect struct {
	Steps         int    // statements executed, including preambles
	FinalSQLState string // "" = every step succeeds; otherwise the SQLSTATE the last step must fail with
	LockWait      bool   // the migration must be observed waiting on a lock
}

type scenario struct {
	ID     string
	Title  string
	Run    func(ctx context.Context, e env) ([]Step, *Sync, error)
	Expect Expect
}

// scenarioSQL is the migration SQL of the step scenarios, as written.
var scenarioSQL = map[string][]string{
	"S1":  {"CREATE INDEX ON customer_interactions(kind)"},
	"S2":  {"CREATE INDEX CONCURRENTLY ON customer_interactions(kind)"},
	"S5a": {"ALTER TABLE customer_interactions ADD CONSTRAINT fk2 FOREIGN KEY (customer_id) REFERENCES customers(id)"},
	"S5b": {
		"ALTER TABLE customer_interactions ADD CONSTRAINT fk2 FOREIGN KEY (customer_id) REFERENCES customers(id) NOT VALID",
		"ALTER TABLE customer_interactions VALIDATE CONSTRAINT fk2",
	},
}

// convoyPreamble is what S4 runs on the migration session before the DDL.
const convoyPreamble = "SET lock_timeout = '100ms'"

func steps(id string) func(ctx context.Context, e env) ([]Step, *Sync, error) {
	return func(ctx context.Context, e env) ([]Step, *Sync, error) { return runSteps(ctx, e, scenarioSQL[id]...) }
}

var scenarios = []scenario{
	{"S1", "CREATE INDEX (plain)", steps("S1"), Expect{Steps: 1}},
	{"S2", "CREATE INDEX CONCURRENTLY", steps("S2"), Expect{Steps: 1}},
	{"S3", "convoy: ADD COLUMN behind a long reader, no lock_timeout", func(ctx context.Context, e env) ([]Step, *Sync, error) {
		return convoy(ctx, e, "")
	}, Expect{Steps: 1, LockWait: true}},
	{"S4", "convoy: ADD COLUMN behind a long reader, lock_timeout 100ms", func(ctx context.Context, e env) ([]Step, *Sync, error) {
		return convoy(ctx, e, convoyPreamble)
	}, Expect{Steps: 2, FinalSQLState: "55P03", LockWait: true}},
	{"S5a", "ADD FOREIGN KEY (validating)", steps("S5a"), Expect{Steps: 1}},
	{"S5b", "ADD FOREIGN KEY NOT VALID + VALIDATE", steps("S5b"), Expect{Steps: 2}},
}

// checkNonTransactional rejects a CONCURRENTLY statement that is combined with
// other statements or transaction control: a multi-statement simple query runs
// in one implicit transaction, and CONCURRENTLY must never run inside one.
func checkNonTransactional(sql string) error {
	u := strings.ToUpper(strings.TrimSpace(sql))
	if !strings.Contains(u, "CONCURRENTLY") {
		return nil
	}
	if strings.Contains(strings.TrimRight(u, "; \n\t"), ";") || strings.HasPrefix(u, "BEGIN") || strings.HasPrefix(u, "START TRANSACTION") {
		return fmt.Errorf("CONCURRENTLY must be a single statement outside any transaction: %q", sql)
	}
	return nil
}

// runSteps executes each statement as written, outside any explicit transaction,
// on a dedicated migration session. It stops at the first failing statement.
func runSteps(ctx context.Context, e env, sqls ...string) ([]Step, *Sync, error) {
	m, err := pgx.ConnectConfig(ctx, e.cfg)
	if err != nil {
		return nil, nil, err
	}
	defer m.Close(ctx)
	var steps []Step
	for _, s := range sqls {
		if err := checkNonTransactional(s); err != nil {
			return steps, nil, err
		}
		if strings.Contains(strings.ToUpper(s), "CONCURRENTLY") && m.PgConn().TxStatus() != 'I' {
			return steps, nil, fmt.Errorf("session is in a transaction before %q", s)
		}
		st := execStep(ctx, m, s)
		steps = append(steps, st)
		if st.Error != "" {
			return steps, nil, fmt.Errorf("step %d failed: SQLSTATE %s: %s", len(steps), st.SQLState, st.Error)
		}
	}
	return steps, nil, nil
}

func execStep(ctx context.Context, c *pgx.Conn, sql string) Step {
	start := time.Now()
	_, err := c.PgConn().Exec(ctx, sql).ReadAll()
	st := Step{SQL: sql, DurationMs: ms(time.Since(start))}
	if err != nil {
		st.Error = err.Error()
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			st.SQLState = pgErr.Code
		}
	}
	return st
}

// convoy: session H opens a transaction holding ACCESS SHARE, the migration
// session sends ADD COLUMN (ACCESS EXCLUSIVE), and once the migration is seen
// waiting on a lock in pg_stat_activity, H keeps its transaction until the hold
// time has passed and then commits.
func convoy(ctx context.Context, e env, preamble string) (_ []Step, _ *Sync, err error) {
	h, err := pgx.ConnectConfig(ctx, e.cfg)
	if err != nil {
		return nil, nil, err
	}
	defer h.Close(ctx)
	m, err := pgx.ConnectConfig(ctx, e.cfg)
	if err != nil {
		return nil, nil, err
	}
	defer m.Close(ctx)

	var steps []Step
	if preamble != "" {
		st := execStep(ctx, m, preamble)
		steps = append(steps, st)
		if st.Error != "" {
			return steps, nil, fmt.Errorf("preamble: %s", st.Error)
		}
	}

	if _, err := h.PgConn().Exec(ctx, "BEGIN; SELECT count(*) FROM customer_interactions WHERE id < 10;").ReadAll(); err != nil {
		return nil, nil, fmt.Errorf("session H: %w", err)
	}
	holdStart := time.Now()

	ddl := "ALTER TABLE customer_interactions ADD COLUMN note text"
	// The goroutine is the only user of m until its result is received from
	// done. Every return path below receives it first (cancelling the DDL on
	// early returns), and only then do the deferred closes of m and h run.
	pid := m.PgConn().PID()
	ddlCtx, cancelDDL := context.WithCancel(ctx)
	defer cancelDDL()
	done := make(chan Step, 1)
	var ddlStep *Step
	defer func() {
		if ddlStep == nil {
			cancelDDL()
			st := <-done
			ddlStep = &st
			// pgx's default context handling only closes the client socket:
			// the server backend keeps waiting for the lock and would run
			// the DDL once H lets go. Terminate it while H still holds its
			// lock (the deferred close of h runs after this).
			if terr := terminateBackend(e.cfg, pid); terr != nil {
				err = errors.Join(err, terr)
			}
		}
	}()
	sent := time.Now()
	go func() { done <- execStep(ddlCtx, m, ddl) }()

	sync := &Sync{}
	// Observe the migration backend waiting on a lock; stop early if the DDL already returned.
	for time.Since(sent) < 5*time.Second {
		var waiting bool
		if err := e.observer.QueryRow(ctx, `SELECT coalesce(wait_event_type = 'Lock', false) FROM pg_stat_activity WHERE pid = $1`, pid).Scan(&waiting); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, fmt.Errorf("observe: %w", err)
		}
		if waiting {
			sync.LockWaitObserved = true
			sync.LockWaitObservedMs = ms(time.Since(sent))
			break
		}
		select {
		case st := <-done:
			ddlStep = &st
		case <-time.After(2 * time.Millisecond):
		}
		if ddlStep != nil {
			break
		}
	}
	// The hold is the stimulus: a long-running reader. It is timed, not a synchronization sleep.
	if d := e.hold - time.Since(holdStart); d > 0 {
		time.Sleep(d)
	}
	if _, err := h.PgConn().Exec(ctx, "COMMIT").ReadAll(); err != nil {
		return nil, nil, fmt.Errorf("session H commit: %w", err)
	}
	sync.HoldMs = ms(time.Since(holdStart))
	if ddlStep == nil {
		st := <-done
		ddlStep = &st
	}
	return append(steps, *ddlStep), sync, nil
}

// terminateBackend ends the session pid and waits, bounded, until it is gone,
// on a fresh connection because the caller's context or observer may already
// be dead. It is a no-op when the session has already exited.
func terminateBackend(cfg *pgx.ConnConfig, pid uint32) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return fmt.Errorf("terminate migration session %d: %w", pid, err)
	}
	defer c.Close(ctx)
	// pg_terminate_backend(pid, timeout) waits for the exit; false means the
	// session was already gone or did not exit in time, so check which.
	var gone, alive bool
	if err := c.QueryRow(ctx, `SELECT pg_terminate_backend($1, 2000)`, int64(pid)).Scan(&gone); err != nil {
		return fmt.Errorf("terminate migration session %d: %w", pid, err)
	}
	if gone {
		return nil
	}
	if err := c.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE pid = $1)`, int64(pid)).Scan(&alive); err != nil {
		return fmt.Errorf("terminate migration session %d: %w", pid, err)
	}
	if alive {
		return fmt.Errorf("terminate migration session %d: still present after 2s", pid)
	}
	return nil
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
