package probe

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/pkg/engine/pgcancel"
)

// The lock-target identity keeps every pg_locks column at a fixed position,
// so NULL columns never make two different targets compare equal.
const (
	activitySQL = `SELECT pid, coalesce(wait_event_type, ''), coalesce(wait_event, ''), coalesce(state, ''), query_start
FROM pg_stat_activity WHERE pid = ANY($1)`
	locksSQL = `SELECT pid, format('%s/%s/%s/%s/%s/%s/%s/%s/%s/%s', locktype, database, relation, page, tuple,
	virtualxid, transactionid, classid, objid, objsubid), waitstart, pg_blocking_pids(pid)
FROM pg_locks WHERE NOT granted AND pid = ANY($1)`
)

// pgSource polls one dedicated connection in autocommit: every statement is
// its own transaction, so each poll reads a fresh activity snapshot.
type pgSource struct{ conn *pgx.Conn }

// StartLockSampler connects to cfg (any database of the server that runs the
// probes) and starts a Sampler polling the backends live returns. Start it
// before the window to judge and stop it after every judged sample finished.
func StartLockSampler(ctx context.Context, cfg *pgx.ConnConfig, live func() []Backend, interval time.Duration) (*Sampler, error) {
	c := pgcancel.Server(cfg.Copy())
	c.RuntimeParams["application_name"] = "pgairlock_lock_sampler"
	c.RuntimeParams["statement_timeout"] = "1000"
	conn, err := pgx.ConnectConfig(ctx, c)
	if err != nil {
		return nil, fmt.Errorf("lock sampler: connect: %w", err)
	}
	s := StartSampler(&pgSource{conn: conn}, live, interval)
	s.closer = func() {
		ctx, cancel := context.WithTimeout(context.Background(), DefaultClientMargin)
		defer cancel()
		_ = conn.Close(ctx)
	}
	return s, nil
}

func (s *pgSource) Poll(ctx context.Context, watch []Backend) (Poll, error) {
	p := Poll{Watched: watch}
	pids := make([]int32, len(watch))
	for i, b := range watch {
		pids[i] = b.PID
	}
	p.ClientBefore = time.Now()
	if err := s.conn.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&p.TBefore); err != nil {
		return p, fmt.Errorf("lock sampler: t_before: %w", err)
	}
	p.ClientAfter = time.Now()
	rows, _ := s.conn.Query(ctx, activitySQL, pids)
	var err error
	p.Activity, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Activity, error) {
		var a Activity
		var qs *time.Time
		err := r.Scan(&a.PID, &a.WaitEventType, &a.WaitEvent, &a.State, &qs)
		if qs != nil {
			a.QueryStart = *qs
		}
		return a, err
	})
	if err != nil {
		return p, fmt.Errorf("lock sampler: pg_stat_activity: %w", err)
	}
	rows, _ = s.conn.Query(ctx, locksSQL, pids)
	p.Locks, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (LockRow, error) {
		var l LockRow
		return l, r.Scan(&l.PID, &l.Target, &l.WaitStart, &l.Blockers)
	})
	if err != nil {
		return p, fmt.Errorf("lock sampler: pg_locks: %w", err)
	}
	if err := s.conn.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&p.TAfter); err != nil {
		return p, fmt.Errorf("lock sampler: t_after: %w", err)
	}
	return p, nil
}
