package probe

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/pkg/engine/pgcancel"
)

// One poll is one simple-protocol call of four statements, so it costs one
// round trip and runs as one implicit transaction: a fresh activity snapshot
// per poll. clock_timestamp() is wall-clock per call, so the first and the
// last statement bracket the activity and lock reads. Times are returned as
// integer microseconds since the epoch (timestamptz resolution), so parsing
// the text results never depends on DateStyle or TimeZone. The lock-target
// identity keeps every pg_locks column at a fixed position, so NULL columns
// never make two different targets compare equal.
const (
	clockSQL    = `SELECT ` + `(extract(epoch FROM clock_timestamp()) * 1000000)::bigint`
	activitySQL = `SELECT pid, coalesce(wait_event_type, ''), coalesce(wait_event, ''), coalesce(state, ''),
	(extract(epoch FROM query_start) * 1000000)::bigint
FROM pg_stat_activity WHERE pid = ANY(%s)`
	locksSQL = `SELECT pid, format('%%s/%%s/%%s/%%s/%%s/%%s/%%s/%%s/%%s/%%s', locktype, database, relation, page, tuple,
	virtualxid, transactionid, classid, objid, objsubid), (extract(epoch FROM waitstart) * 1000000)::bigint,
	array_to_string(pg_blocking_pids(pid), ',')
FROM pg_locks WHERE NOT granted AND pid = ANY(%s)`
)

// pollSQL is the four-statement poll of pids. PIDs are integers formatted by
// the engine, never text from a session.
func pollSQL(pids []int32) string {
	parts := make([]string, len(pids))
	for i, p := range pids {
		parts[i] = strconv.FormatInt(int64(p), 10)
	}
	arr := "ARRAY[" + strings.Join(parts, ",") + "]::int[]"
	return clockSQL + ";\n" + fmt.Sprintf(activitySQL, arr) + ";\n" + fmt.Sprintf(locksSQL, arr) + ";\n" + clockSQL
}

// pgSource polls one dedicated connection, one call per poll.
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
	res, err := s.conn.PgConn().Exec(ctx, pollSQL(pids)).ReadAll()
	p.ClientAfter = time.Now()
	if err != nil {
		return p, fmt.Errorf("lock sampler: poll: %w", err)
	}
	if len(res) != 4 || len(res[0].Rows) != 1 || len(res[3].Rows) != 1 {
		return p, fmt.Errorf("lock sampler: poll returned %d result sets, want 4", len(res))
	}
	if p.TBefore, err = usTime(res[0].Rows[0][0]); err != nil {
		return p, fmt.Errorf("lock sampler: t_before: %w", err)
	}
	if p.TAfter, err = usTime(res[3].Rows[0][0]); err != nil {
		return p, fmt.Errorf("lock sampler: t_after: %w", err)
	}
	for _, r := range res[1].Rows {
		a := Activity{WaitEventType: string(r[1]), WaitEvent: string(r[2]), State: string(r[3])}
		if a.PID, err = pid(r[0]); err != nil {
			return p, fmt.Errorf("lock sampler: pg_stat_activity: %w", err)
		}
		if r[4] != nil {
			if a.QueryStart, err = usTime(r[4]); err != nil {
				return p, fmt.Errorf("lock sampler: pg_stat_activity: %w", err)
			}
		}
		p.Activity = append(p.Activity, a)
	}
	for _, r := range res[2].Rows {
		l := LockRow{Target: string(r[1])}
		if l.PID, err = pid(r[0]); err != nil {
			return p, fmt.Errorf("lock sampler: pg_locks: %w", err)
		}
		if r[2] != nil {
			ws, err := usTime(r[2])
			if err != nil {
				return p, fmt.Errorf("lock sampler: pg_locks: %w", err)
			}
			l.WaitStart = &ws
		}
		for _, b := range strings.Split(string(r[3]), ",") {
			if b == "" {
				continue
			}
			v, err := pid([]byte(b))
			if err != nil {
				return p, fmt.Errorf("lock sampler: pg_blocking_pids: %w", err)
			}
			l.Blockers = append(l.Blockers, v)
		}
		p.Locks = append(p.Locks, l)
	}
	return p, nil
}

// usTime parses integer microseconds since the Unix epoch.
func usTime(b []byte) (time.Time, error) {
	v, err := strconv.ParseInt(string(b), 10, 64)
	if err != nil {
		return time.Time{}, err
	}
	return time.UnixMicro(v).UTC(), nil
}

func pid(b []byte) (int32, error) {
	v, err := strconv.ParseInt(string(b), 10, 32)
	return int32(v), err
}
