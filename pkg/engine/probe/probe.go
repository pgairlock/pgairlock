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

// running is one probe with its dedicated connection. Only the probe's own
// goroutine touches conn; mu guards samples.
type running struct {
	target  Target
	cfg     *pgx.ConnConfig
	conn    *pgx.Conn // nil after the connection was found broken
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
		p, err := newRunning(ctx, cfg, t, statementTimeout)
		if err != nil {
			r.closeAll()
			return nil, err
		}
		r.probes = append(r.probes, p)
	}
	for _, p := range r.probes {
		r.wg.Add(1)
		go r.loop(p)
	}
	return r, nil
}

func newRunning(ctx context.Context, cfg *pgx.ConnConfig, t Target, statementTimeout time.Duration) (*running, error) {
	c := cfg.Copy()
	c.RuntimeParams["statement_timeout"] = fmt.Sprint(statementTimeout.Milliseconds())
	c.RuntimeParams["application_name"] = "pgairlock_probe_" + string(t.Kind)
	p := &running{target: t, cfg: c, sql: probeSQL(t)}
	if err := p.connect(ctx); err != nil {
		return nil, fmt.Errorf("probe %s: connect: %w", t, err)
	}
	if _, err := p.exec(ctx); err != nil {
		p.close()
		return nil, fmt.Errorf("probe %s: warm-up: %w", t, err)
	}
	return p, nil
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
		p.close()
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
		s := p.sampleOnce(next)
		p.mu.Lock()
		p.samples = append(p.samples, s)
		p.mu.Unlock()
		end := s.StartedAt.Add(s.Duration)
		next = s.ScheduledAt.Add(r.interval)
		if next.Before(end) {
			next = end
		}
	}
}

// sampleOnce takes one sample. If the previous sample found the connection
// broken, the connection is replaced first; the reconnect time is part of
// this sample, and a failed reconnect is recorded as this sample's error.
func (p *running) sampleOnce(sched time.Time) Sample {
	started := time.Now()
	// No caller context: a probe is never cancelled mid-flight by the
	// runner; statement_timeout bounds it.
	ctx := context.Background()
	var lowerBound bool
	var err error
	if p.conn == nil || p.conn.IsClosed() {
		p.close()
		if cerr := p.connect(ctx); cerr != nil {
			err = fmt.Errorf("probe %s: reconnect: %w", p.target, cerr)
		}
	}
	if err == nil {
		lowerBound, err = p.exec(ctx)
	}
	return Sample{ScheduledAt: sched, StartedAt: started, Duration: time.Since(started), Err: err, LowerBound: lowerBound}
}

func (p *running) connect(ctx context.Context) error {
	conn, err := pgx.ConnectConfig(ctx, p.cfg)
	if err != nil {
		return err
	}
	p.conn = conn
	return nil
}

func (p *running) close() {
	if p.conn != nil {
		_ = p.conn.Close(context.Background())
		p.conn = nil
	}
}

// exec runs the probe once. It returns lowerBound=true when statement_timeout fired.
// After an error the connection must be idle (no open transaction) before the
// next sample: see restoreIdle.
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
		if err == nil && (len(res) != 3 || res[1].CommandTag.RowsAffected() != 1) {
			err = fmt.Errorf("sentinel row %d missing in %s", p.target.Key, p.target.Table)
		}
	default:
		err = fmt.Errorf("unknown probe kind %q", p.target.Kind)
	}
	var pgErr *pgconn.PgError
	lowerBound := errors.As(err, &pgErr) && pgErr.Code == "57014" // query_canceled by statement_timeout
	if err != nil {
		err = p.restoreIdle(err)
	}
	return lowerBound, err
}

// restoreIdle ends a transaction left aborted by a failed probe. A failed
// ROLLBACK, or a connection that is still not idle, is joined to the probe
// error and the connection is dropped, so the next sample replaces it.
func (p *running) restoreIdle(err error) error {
	if p.conn.IsClosed() {
		p.close()
		return err
	}
	if p.conn.PgConn().TxStatus() != 'I' {
		if _, rerr := p.conn.PgConn().Exec(context.Background(), "ROLLBACK").ReadAll(); rerr != nil {
			p.close()
			return errors.Join(err, fmt.Errorf("probe %s: rollback failed, connection will be replaced: %w", p.target, rerr))
		}
		if p.conn.PgConn().TxStatus() != 'I' {
			p.close()
			return errors.Join(err, fmt.Errorf("probe %s: connection not idle after rollback, connection will be replaced", p.target))
		}
	}
	return err
}

func probeSQL(t Target) string {
	tbl := pgx.Identifier(strings.Split(t.Table, ".")).Sanitize()
	if t.Kind == Write {
		col := pgx.Identifier{t.Column}.Sanitize()
		return fmt.Sprintf("BEGIN; UPDATE %s SET %s = %s WHERE id = %d; ROLLBACK", tbl, col, col, t.Key)
	}
	return fmt.Sprintf("SELECT 1 FROM %s WHERE id = $1", tbl)
}
