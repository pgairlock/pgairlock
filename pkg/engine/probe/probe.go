package probe

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Kind is the probe type.
type Kind string

const (
	// Read runs SELECT 1 FROM t WHERE id = $1 (blocked only by ACCESS EXCLUSIVE).
	Read Kind = "read"
	// Write runs BEGIN; UPDATE t SET col = col WHERE id = <sentinel>; ROLLBACK
	// (ROW EXCLUSIVE: blocked by SHARE, SHARE ROW EXCLUSIVE, EXCLUSIVE, ACCESS EXCLUSIVE).
	Write Kind = "write"
)

// Defaults from the technical contract (section 4.5).
const (
	DefaultInterval         = 10 * time.Millisecond
	DefaultStatementTimeout = 60 * time.Second
)

// Target is one probe on one table.
type Target struct {
	Kind   Kind
	Table  string // unqualified or schema-qualified table name
	Key    int64  // primary key of the sentinel row
	Column string // column rewritten by the write probe (SET col = col)
}

func (t Target) String() string { return fmt.Sprintf("%s:%s", t.Kind, t.Table) }

// Series is the recorded samples of one target.
type Series struct {
	Target  Target
	Samples []Sample
}

// Runner runs a set of probes, each on its own dedicated connection.
type Runner struct {
	interval time.Duration
	stop     chan struct{}
	wg       sync.WaitGroup
	probes   []*running
}

type running struct {
	target  Target
	conn    *pgx.Conn
	sql     string
	mu      sync.Mutex
	samples []Sample
}

// Start opens one connection per target (with statement_timeout set),
// runs one warm-up execution per probe and starts sampling every interval.
// Warm-up failures (for example, a missing sentinel row) abort Start.
func Start(ctx context.Context, cfg *pgx.ConnConfig, targets []Target, interval, statementTimeout time.Duration) (*Runner, error) {
	if interval <= 0 {
		interval = DefaultInterval
	}
	if statementTimeout <= 0 {
		statementTimeout = DefaultStatementTimeout
	}
	r := &Runner{interval: interval, stop: make(chan struct{})}
	for _, t := range targets {
		c := cfg.Copy()
		c.RuntimeParams["statement_timeout"] = fmt.Sprint(statementTimeout.Milliseconds())
		c.RuntimeParams["application_name"] = "pgairlock_probe_" + string(t.Kind)
		conn, err := pgx.ConnectConfig(ctx, c)
		if err != nil {
			r.closeAll()
			return nil, fmt.Errorf("probe %s: connect: %w", t, err)
		}
		p := &running{target: t, conn: conn, sql: probeSQL(t)}
		r.probes = append(r.probes, p)
		if _, err := p.exec(ctx); err != nil {
			r.closeAll()
			return nil, fmt.Errorf("probe %s: warm-up: %w", t, err)
		}
	}
	for _, p := range r.probes {
		r.wg.Add(1)
		go r.loop(p)
	}
	return r, nil
}

// PIDs returns the backend PIDs of the probe connections.
func (r *Runner) PIDs() []uint32 {
	out := make([]uint32, 0, len(r.probes))
	for _, p := range r.probes {
		out = append(out, p.conn.PgConn().PID())
	}
	return out
}

// Stop lets in-flight probes finish, stops sampling, closes the connections
// and returns every recorded sample.
func (r *Runner) Stop() []Series {
	close(r.stop)
	r.wg.Wait()
	out := make([]Series, 0, len(r.probes))
	for _, p := range r.probes {
		p.mu.Lock()
		out = append(out, Series{Target: p.target, Samples: append([]Sample(nil), p.samples...)})
		p.mu.Unlock()
	}
	r.closeAll()
	return out
}

func (r *Runner) closeAll() {
	for _, p := range r.probes {
		_ = p.conn.Close(context.Background())
	}
}

// loop schedules a probe every interval. A probe is serial on its connection:
// when a sample overruns its slot (it was blocked), the next sample is due at
// the moment the previous one ended. Lateness relative to that due time is
// therefore client-side delay only, and is what Summarize reports as a gap.
func (r *Runner) loop(p *running) {
	defer r.wg.Done()
	next := time.Now()
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		if d := time.Until(next); d > 0 {
			timer.Reset(d)
			select {
			case <-r.stop:
				return
			case <-timer.C:
			}
		} else {
			select {
			case <-r.stop:
				return
			default:
			}
		}
		sched := next
		started := time.Now()
		// No caller context: a probe is never cancelled mid-flight by the
		// runner; statement_timeout bounds it.
		lowerBound, err := p.exec(context.Background())
		end := time.Now()
		p.mu.Lock()
		p.samples = append(p.samples, Sample{ScheduledAt: sched, StartedAt: started, Duration: end.Sub(started), Err: err, LowerBound: lowerBound})
		p.mu.Unlock()
		next = sched.Add(r.interval)
		if next.Before(end) {
			next = end
		}
	}
}

// exec runs the probe once. It returns lowerBound=true when statement_timeout fired.
func (p *running) exec(ctx context.Context) (bool, error) {
	var err error
	switch p.target.Kind {
	case Read:
		var one int
		err = p.conn.QueryRow(ctx, p.sql, p.target.Key).Scan(&one)
		if errors.Is(err, pgx.ErrNoRows) {
			err = fmt.Errorf("sentinel row %d missing in %s", p.target.Key, p.target.Table)
		}
	case Write:
		var res []*pgconn.Result
		res, err = p.conn.PgConn().Exec(ctx, p.sql).ReadAll()
		if err != nil {
			// The explicit transaction is left aborted; end it so the next sample starts clean.
			_, _ = p.conn.PgConn().Exec(context.Background(), "ROLLBACK").ReadAll()
		} else if len(res) != 3 || res[1].CommandTag.RowsAffected() != 1 {
			err = fmt.Errorf("sentinel row %d missing in %s", p.target.Key, p.target.Table)
		}
	default:
		err = fmt.Errorf("unknown probe kind %q", p.target.Kind)
	}
	var pgErr *pgconn.PgError
	lowerBound := errors.As(err, &pgErr) && pgErr.Code == "57014" // query_canceled by statement_timeout
	return lowerBound, err
}

func probeSQL(t Target) string {
	tbl := pgx.Identifier(strings.Split(t.Table, ".")).Sanitize()
	if t.Kind == Write {
		col := pgx.Identifier{t.Column}.Sanitize()
		return fmt.Sprintf("BEGIN; UPDATE %s SET %s = %s WHERE id = %d; ROLLBACK", tbl, col, col, t.Key)
	}
	return fmt.Sprintf("SELECT 1 FROM %s WHERE id = $1", tbl)
}
