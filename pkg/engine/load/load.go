// Package load replays a declared synthetic workload (pkg/engine/workload)
// against a clone: open-loop at the offered QPS, on a bounded set of
// dedicated connections, in the deterministic order of the workload's seed.
package load

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/pgairlock/pgairlock/pkg/engine/pgcancel"
	"github.com/pgairlock/pgairlock/pkg/engine/workload"
)

// Defaults and hard caps. The caps bound the replay whatever the workload
// file declares (it allows up to 1,000,000 QPS and 1024 connections).
const (
	DefaultTimeout        = time.Second
	DefaultMaxConcurrency = 32
	DefaultMaxQPS         = 2000
	DefaultMaxSamples     = 1 << 20
	DefaultConnectTimeout = 5 * time.Second
	// clientMargin is added to Timeout for the client-side deadline of one
	// query, so a server that stops responding still ends it.
	clientMargin = 2 * time.Second
)

// AppName is the application_name of every replay connection.
const AppName = "pgairlock_workload"

// Options configures a replay. Zero values take the defaults.
type Options struct {
	Timeout        time.Duration // statement_timeout of every query
	MaxConcurrency int           // cap on workers (connections)
	MaxQPS         int           // cap on the offered rate
	MaxSamples     int           // cap on stored samples
	ConnectTimeout time.Duration
}

func (o Options) withDefaults() Options {
	if o.Timeout <= 0 {
		o.Timeout = DefaultTimeout
	}
	if o.MaxConcurrency <= 0 {
		o.MaxConcurrency = DefaultMaxConcurrency
	}
	if o.MaxQPS <= 0 {
		o.MaxQPS = DefaultMaxQPS
	}
	if o.MaxSamples <= 0 {
		o.MaxSamples = DefaultMaxSamples
	}
	if o.ConnectTimeout <= 0 {
		o.ConnectTimeout = DefaultConnectTimeout
	}
	return o
}

// limits returns the effective rate and worker count for wl.
func (o Options) limits(wl workload.Config) (qps, workers int) {
	o = o.withDefaults()
	return max(1, min(wl.OfferedQPS, o.MaxQPS)), max(1, min(wl.Concurrency, o.MaxConcurrency))
}

// Replayer is a running replay. Call Stop exactly once to end it.
type Replayer struct {
	wl      workload.Config
	o       Options
	res     Result
	ctx     context.Context
	cancel  context.CancelFunc
	stop    chan struct{}
	jobs    chan job
	wg      sync.WaitGroup
	mu      sync.Mutex // guards res.Samples, res.Unrecorded, res.Mark
	stopped sync.Once
}

type job struct {
	query int
	args  []any
	at    time.Time
}

// Start opens one connection per worker on cfg (with statement_timeout and
// a server-side cancel, pgcancel.Server) and starts the open-loop schedule.
// A failed connection closes the others and fails Start. Cancelling ctx
// stops the schedule and cancels in-flight queries on the server; Stop must
// still be called to collect the result.
func Start(ctx context.Context, cfg *pgx.ConnConfig, wl workload.Config, o Options) (*Replayer, error) {
	o = o.withDefaults()
	qps, workers := o.limits(wl)
	c := pgcancel.Server(cfg.Copy())
	c.RuntimeParams["statement_timeout"] = fmt.Sprint(o.Timeout.Milliseconds())
	c.RuntimeParams["application_name"] = AppName
	c.ConnectTimeout = o.ConnectTimeout
	conns := make([]*pgx.Conn, 0, workers)
	for range workers {
		conn, err := pgx.ConnectConfig(ctx, c)
		if err != nil {
			for _, open := range conns {
				closeConn(open)
			}
			return nil, fmt.Errorf("load: connect: %w", err)
		}
		conns = append(conns, conn)
	}
	r := &Replayer{wl: wl, o: o, stop: make(chan struct{}), jobs: make(chan job, workers)}
	r.ctx, r.cancel = context.WithCancel(ctx)
	r.res = Result{QPS: qps, Concurrency: workers, Start: time.Now()}
	for _, conn := range conns {
		r.wg.Add(1)
		go r.work(conn, c)
	}
	r.wg.Add(1)
	go r.dispatch()
	return r, nil
}

// Mark records the start of the migration window: slots scheduled from now
// on are in the Migration phase.
func (r *Replayer) Mark() {
	r.mu.Lock()
	r.res.Mark = time.Now()
	r.mu.Unlock()
}

// Stop ends the schedule, waits for in-flight queries (each bounded by its
// statement_timeout), closes every connection and returns the result.
func (r *Replayer) Stop() Result {
	r.stopped.Do(func() {
		r.mu.Lock()
		r.res.End = time.Now()
		r.mu.Unlock()
		close(r.stop)
		r.wg.Wait()
		r.cancel()
	})
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.res
}

// dispatch hands slot i to a worker at Start + i/QPS. A slot that finds the
// queue full is dropped (open loop: the schedule never waits for the
// database); a dispatcher running late issues its overdue slots at once.
func (r *Replayer) dispatch() {
	defer r.wg.Done()
	defer close(r.jobs)
	sched := workload.NewSchedule(r.wl)
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for i := int64(0); ; i++ {
		at := r.res.Start.Add(time.Duration(i * int64(time.Second) / int64(r.res.QPS)))
		if d := time.Until(at); d > 0 {
			timer.Reset(d)
			select {
			case <-r.stop:
				return
			case <-r.ctx.Done():
				return
			case <-timer.C:
			}
		}
		select {
		case <-r.stop:
			return
		case <-r.ctx.Done():
			return
		default:
		}
		it := sched.Next()
		select {
		case r.jobs <- job{query: it.Query, args: it.Args, at: at}:
		default:
			r.record(Sample{Query: it.Query, ScheduledAt: at, Dropped: true})
		}
	}
}

// work runs jobs on its own connection until the queue closes, then closes it.
func (r *Replayer) work(conn *pgx.Conn, cfg *pgx.ConnConfig) {
	defer r.wg.Done()
	defer func() { closeConn(conn) }()
	for j := range r.jobs {
		if r.ctx.Err() != nil { // cancelled: queued slots are never executed
			r.record(Sample{Query: j.query, ScheduledAt: j.at, Dropped: true})
			continue
		}
		var code string
		conn, code = r.exec(conn, cfg, j)
		r.record(Sample{Query: j.query, ScheduledAt: j.at, Latency: time.Since(j.at), Code: code})
	}
}

// exec runs one query, replacing a connection found closed first.
func (r *Replayer) exec(conn *pgx.Conn, cfg *pgx.ConnConfig, j job) (*pgx.Conn, string) {
	if conn == nil || conn.IsClosed() {
		closeConn(conn)
		cctx, cancel := context.WithTimeout(r.ctx, r.o.ConnectTimeout)
		c, err := pgx.ConnectConfig(cctx, cfg)
		cancel()
		if err != nil {
			return nil, errCode(r.ctx, err)
		}
		conn = c
	}
	ctx, cancel := context.WithTimeout(r.ctx, r.o.Timeout+clientMargin)
	defer cancel()
	_, err := conn.Exec(ctx, r.wl.Mix[j.query].SQL, j.args...)
	if err != nil {
		return conn, errCode(r.ctx, err)
	}
	return conn, ""
}

func errCode(ctx context.Context, err error) string {
	var pgErr *pgconn.PgError
	switch {
	case errors.As(err, &pgErr):
		return pgErr.Code
	case ctx.Err() != nil:
		return CodeCanceled
	default:
		return CodeClient
	}
}

func (r *Replayer) record(s Sample) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.res.Samples) >= r.o.MaxSamples {
		r.res.Unrecorded++
		return
	}
	r.res.Samples = append(r.res.Samples, s)
}

func closeConn(c *pgx.Conn) {
	if c == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), clientMargin)
	defer cancel()
	_ = c.Close(ctx)
}
