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
	"github.com/pgairlock/pgairlock/pkg/engine/pgcancel"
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
	opts    Options
	conn    *pgx.Conn // nil after the connection was found broken
	sql     string
	mu      sync.Mutex
	samples []Sample
	backend Backend // guarded by mu; written only by the probe's goroutine
	gen     uint64  // connection generation, incremented on every connect
}

// Options configures a Runner. Zero values take the defaults.
type Options struct {
	Interval         time.Duration // DefaultInterval
	StatementTimeout time.Duration // server-side bound per probe, DefaultStatementTimeout
	// ConnectTimeout bounds each (re)connect, DefaultConnectTimeout.
	ConnectTimeout time.Duration
	// ClientMargin is added to StatementTimeout for the client-side deadline
	// of one execution, so a server or network that stops responding still
	// ends the sample (as an error) instead of hanging; DefaultClientMargin.
	ClientMargin time.Duration
}

// Client-side defaults. ClientMargin also bounds a rollback recovery and a close.
const (
	DefaultConnectTimeout = 5 * time.Second
	DefaultClientMargin   = 2 * time.Second
)

func (o Options) withDefaults() Options {
	if o.Interval <= 0 {
		o.Interval = DefaultInterval
	}
	if o.StatementTimeout <= 0 {
		o.StatementTimeout = DefaultStatementTimeout
	}
	if o.ConnectTimeout <= 0 {
		o.ConnectTimeout = DefaultConnectTimeout
	}
	if o.ClientMargin <= 0 {
		o.ClientMargin = DefaultClientMargin
	}
	return o
}

// MaxSample bounds one sample: a close and reconnect, one execution with its
// client deadline, and a rollback recovery or close. Stop returns within
// about this bound.
func (o Options) MaxSample() time.Duration {
	o = o.withDefaults()
	return o.ConnectTimeout + o.StatementTimeout + 4*o.ClientMargin
}

// Start opens one connection per target (with statement_timeout set),
// runs one warm-up execution per probe and starts sampling every interval.
// Warm-up failures (for example, a missing sentinel row) abort Start.
func Start(ctx context.Context, cfg *pgx.ConnConfig, targets []Target, interval, statementTimeout time.Duration) (*Runner, error) {
	return StartWith(ctx, cfg, targets, Options{Interval: interval, StatementTimeout: statementTimeout})
}

// StartWith is Start with all options.
func StartWith(ctx context.Context, cfg *pgx.ConnConfig, targets []Target, o Options) (*Runner, error) {
	o = o.withDefaults()
	r := &Runner{interval: o.Interval, stop: make(chan struct{})}
	for _, t := range targets {
		p, err := newRunning(ctx, cfg, t, o)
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

func newRunning(ctx context.Context, cfg *pgx.ConnConfig, t Target, o Options) (*running, error) {
	o = o.withDefaults()
	// The client deadline stays exact (a hung sample is bounded by MaxSample)
	// even when cfg cancels on the server: statement_timeout bounds the probe
	// statement on the server, and the clone's DROP ... WITH (FORCE) ends it.
	c := pgcancel.Client(cfg.Copy())
	c.RuntimeParams["statement_timeout"] = fmt.Sprint(o.StatementTimeout.Milliseconds())
	c.RuntimeParams["application_name"] = "pgairlock_probe_" + string(t.Kind)
	c.ConnectTimeout = o.ConnectTimeout
	p := &running{target: t, cfg: c, opts: o, sql: probeSQL(t)}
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

// Backends returns the live probe connections (PID and generation), for the
// lock-wait sampler. Safe to call while the runner samples.
func (r *Runner) Backends() []Backend {
	out := make([]Backend, 0, len(r.probes))
	for _, p := range r.probes {
		p.mu.Lock()
		if p.backend.PID != 0 {
			out = append(out, p.backend)
		}
		p.mu.Unlock()
	}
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
	// No caller context: a probe is never cancelled by the runner. The
	// server bounds it with statement_timeout, and the client-side deadlines
	// below bound it when the server or network stops responding.
	ctx := context.Background()
	var lowerBound, reconnected bool
	var err error
	if p.conn == nil || p.conn.IsClosed() {
		reconnected = true
		p.close()
		if cerr := p.connect(ctx); cerr != nil {
			err = fmt.Errorf("probe %s: reconnect: %w", p.target, cerr)
		}
	}
	backend := p.backend // exec may close the connection; the sample ran on this one
	var execStart, execEnd time.Time
	if err == nil {
		execStart = time.Now()
		lowerBound, err = p.exec(ctx)
		execEnd = time.Now()
	}
	return Sample{ScheduledAt: sched, StartedAt: started, Duration: time.Since(started), Err: err, LowerBound: lowerBound,
		Backend: backend, ExecStart: execStart, ExecEnd: execEnd, Reconnected: reconnected}
}

func (p *running) connect(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, p.opts.ConnectTimeout)
	defer cancel()
	conn, err := pgx.ConnectConfig(ctx, p.cfg)
	if err != nil {
		return err
	}
	p.conn = conn
	p.gen++
	p.mu.Lock()
	p.backend = Backend{PID: int32(conn.PgConn().PID()), Gen: p.gen}
	p.mu.Unlock()
	return nil
}

func (p *running) close() {
	if p.conn != nil {
		ctx, cancel := context.WithTimeout(context.Background(), p.opts.ClientMargin)
		_ = p.conn.Close(ctx)
		cancel()
		p.conn = nil
		p.mu.Lock()
		p.backend = Backend{}
		p.mu.Unlock()
	}
}

// exec runs the probe once under a client-side deadline of statement_timeout
// plus ClientMargin. It returns lowerBound=true when statement_timeout fired.
// A client deadline means the connection stopped responding: the sample is an
// error and the connection is dropped, so the next sample replaces it.
// After any other error the connection must be idle before the next sample:
// see restoreIdle.
func (p *running) exec(parent context.Context) (bool, error) {
	ctx, cancel := context.WithTimeout(parent, p.opts.StatementTimeout+p.opts.ClientMargin)
	defer cancel()
	lowerBound, err := p.execOnce(ctx)
	if err != nil && ctx.Err() != nil {
		p.close()
		return false, fmt.Errorf("probe %s: no response within the client deadline %v, connection will be replaced: %w",
			p.target, p.opts.StatementTimeout+p.opts.ClientMargin, err)
	}
	if err != nil {
		err = p.restoreIdle(err)
	}
	return lowerBound, err
}

func (p *running) execOnce(ctx context.Context) (bool, error) {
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
		ctx, cancel := context.WithTimeout(context.Background(), p.opts.ClientMargin)
		_, rerr := p.conn.PgConn().Exec(ctx, "ROLLBACK").ReadAll()
		cancel()
		if rerr != nil {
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

// SplitQualified splits a possibly schema-qualified table name into its parts.
// Double-quoted parts are taken literally ("" is an embedded quote), so names
// containing dots, quotes, semicolons, comment markers or newlines are kept
// intact; unquoted parts are split on dots. The result is only ever used
// through pgx.Identifier.Sanitize, never spliced into SQL as text.
func SplitQualified(name string) pgx.Identifier {
	var parts pgx.Identifier
	var cur strings.Builder
	inQuote := false
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case inQuote && c == '"' && i+1 < len(name) && name[i+1] == '"':
			cur.WriteByte('"')
			i++
		case c == '"' && (inQuote || cur.Len() == 0):
			inQuote = !inQuote
		case !inQuote && c == '.':
			parts = append(parts, cur.String())
			cur.Reset()
		default:
			cur.WriteByte(c)
		}
	}
	return append(parts, cur.String())
}

// probeSQL builds the probe statement from fixed templates: identifiers are
// quoted with pgx.Identifier.Sanitize and the key is an integer (a $1
// parameter for the read probe).
func probeSQL(t Target) string {
	tbl := SplitQualified(t.Table).Sanitize()
	if t.Kind == Write {
		col := pgx.Identifier{t.Column}.Sanitize()
		return fmt.Sprintf("BEGIN; UPDATE %s SET %s = %s WHERE id = %d; ROLLBACK", tbl, col, col, t.Key)
	}
	return fmt.Sprintf("SELECT 1 FROM %s WHERE id = $1", tbl)
}
