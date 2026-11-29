package app

import (
	"context"
	"fmt"
	"time"

	"github.com/pgairlock/pgairlock/internal/store"
)

// heartbeatRun keeps the slot alive until the use case returns. A failed write
// cancels the work; each write is bounded so a database outage cannot hang it.
func (a *App) heartbeatRun(ctx context.Context, run int64) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(ctx)
	var ticks <-chan time.Time
	var stop func()
	if a.runHeartbeatTicker != nil {
		ticks, stop = a.runHeartbeatTicker()
	} else {
		ticker := time.NewTicker(store.RunHeartbeatInterval)
		ticks, stop = ticker.C, ticker.Stop
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticks:
				writeCtx, finish := context.WithTimeout(ctx, store.RunHeartbeatInterval)
				err := a.st.HeartbeatRun(writeCtx, run, a.Now())
				finish()
				if err != nil {
					cancel(fmt.Errorf("heartbeat run: %w", err))
					return
				}
			}
		}
	}()
	return ctx, func() { cancel(nil); <-done }
}
