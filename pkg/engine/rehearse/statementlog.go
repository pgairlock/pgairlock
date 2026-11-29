package rehearse

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// logTracer reports the SQL text of every statement sent through a traced
// pgx connection (Query, QueryRow, Exec; any protocol). The migration itself
// is sent through the raw connection (byte-identical, not traced here).
type logTracer struct{ f func(string) }

func (l logTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	l.f(d.SQL)
	return ctx
}

func (logTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// traced returns cfg with the statement log attached (when configured).
func (r *run) traced(cfg *pgx.ConnConfig) *pgx.ConnConfig {
	if r.o.StatementLog != nil {
		cfg.Tracer = logTracer{r.o.StatementLog}
	}
	return cfg
}
