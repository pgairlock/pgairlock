package rehearse

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	"github.com/pgairlock/pgairlock/pkg/engine/attack/adversary"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
	"github.com/pgairlock/pgairlock/pkg/llm"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// AdversaryOptions turns the adversary on for a rehearsal. Off when nil.
type AdversaryOptions struct {
	Model adversary.Completer // the model gateway (*llm.Gateway) or a fake
	// Label identifies the configuration in the manifest, e.g. "openrouter:openai/gpt-4.1-nano".
	Label string
	// AuthorFamily is the model family that authored the change ("" = unknown);
	// the adversary is skipped when it equals the model's family.
	AuthorFamily string
}

// adversaryCatalog offers every registered attack that applies to the plan,
// with a closed parameter schema the runner honours: tables from the plan,
// hold_ms for ATK-005a and ATK-006. Required attacks (from the plan table) are marked.
func adversaryCatalog(pl plan.Plan, env attack.Env) []adversary.Template {
	required := requiredAttacks(pl)
	var out []adversary.Template
	for _, a := range attack.All() {
		subjects := a.Subjects(pl)
		if len(subjects) == 0 {
			continue
		}
		var tables []string
		for _, s := range subjects {
			if s != "" {
				tables = append(tables, s)
			}
		}
		props := map[string]any{}
		var req []string
		if len(tables) > 0 {
			props["table"] = map[string]any{"enum": tables}
			req = append(req, "table")
		}
		if a.ID() == "ATK-005a" || a.ID() == "ATK-006" {
			props["hold_ms"] = map[string]any{"type": "integer", "minimum": 1000, "maximum": 30000}
			req = append(req, "hold_ms")
		}
		sch := map[string]any{"type": "object", "additionalProperties": false, "properties": props}
		if len(req) > 0 {
			sch["required"] = req
		}
		raw, _ := json.Marshal(sch)
		invariants := map[string]string{}
		for _, s := range subjects {
			invariants[s] = a.Invariant(s)
		}
		out = append(out, adversary.Template{Invariants: invariants,
			ID: a.ID(), Summary: summary(a), Params: raw, Required: slices.Contains(required, a.ID()),
			Defaults: a.Params(env, subjects[0]),
		})
	}
	return out
}

// summary is the first heading of the attack's documentation.
func summary(a attack.Attack) string {
	for _, l := range strings.Split(a.Fixtures().Doc, "\n") {
		if l = strings.TrimSpace(strings.TrimLeft(l, "# ")); l != "" {
			return l
		}
	}
	return a.ID()
}

// runnerParams converts lossless JSON numbers to float64, the type attack runners read.
func runnerParams(p proof.AttackParams) proof.AttackParams {
	out := proof.AttackParams{}
	for k, v := range p {
		out[k] = runnerValue(v)
	}
	return out
}

func runnerValue(v any) any {
	switch x := v.(type) {
	case json.Number:
		if f, err := x.Float64(); err == nil {
			return f
		}
		return x.String()
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = runnerValue(e)
		}
		return out
	}
	return v
}

// executor runs adversary-chosen templates with the rehearsal's own runners,
// each on a fresh clone; observations go into the proof's book.
type executor struct {
	r    *run
	plan plan.Plan
	env  attack.Env
}

func (e executor) Execute(ctx context.Context, p adversary.Planned) (proof.Attack, error) {
	a, ok := attack.Get(p.Template)
	if !ok {
		return proof.Attack{}, fmt.Errorf("rehearse: template %s is not registered", p.Template)
	}
	subjects := a.Subjects(e.plan)
	subject := subjects[0]
	if t, ok := p.Params["table"].(string); ok {
		if !slices.Contains(subjects, t) {
			return proof.Attack{}, fmt.Errorf("rehearse: %s does not apply to %s", p.Template, t)
		}
		subject = t
	}
	env := e.env
	env.Params = runnerParams(p.Params)
	// Like the catalog attacks: fresh clone(s) under the lease, one lease step.
	res, err := e.r.runAttack(ctx, env, plannedRun{attack: a, subject: subject})
	if err != nil {
		if ctx.Err() != nil {
			return proof.Attack{}, err // cancelled: the rehearsal stops
		}
		// The catalog evidence is complete; this run is recorded as not executed.
		return proof.Attack{}, fmt.Errorf("%w: %v", adversary.ErrNotExecuted, err)
	}
	res.ID, res.Origin = p.AttackID, p.Origin
	return res, nil
}

// runAdversary asks the model for extra runs after the catalog attacks ran,
// executes the valid ones and records runs, events (as observations and
// warnings) in the proof. The verdict is still computed from observations.
func (r *run) runAdversary(ctx context.Context, p *proof.Proof, env attack.Env) error {
	ao := r.o.Adversary
	in := llm.Input{SchemaDDL: r.ddl, Migration: []llm.MigrationText{{File: r.o.Forward.Name, SQL: r.o.Forward.SQL}}}
	if r.o.Undo != nil {
		in.Migration = append(in.Migration, llm.MigrationText{File: r.o.Undo.Name, SQL: r.o.Undo.SQL})
	}
	for _, s := range r.plan.Statements {
		if len(s.Subjects) > 0 {
			in.Engine.Operations = append(in.Engine.Operations, llm.Operation{N: s.N, Operation: string(s.Operation), Lock: string(s.Lock), Subjects: s.Subjects})
		}
	}
	for _, o := range r.b.obs {
		in.Engine.ObservationIDs = append(in.Engine.ObservationIDs, o.ID)
	}
	// Every model call is a lease step: it heartbeats, so a slow model never
	// lets the lease expire, and a lost lease cancels the call.
	model := leaseCompleter{inner: ao.Model, r: r}
	res, err := adversary.Run(ctx, model, adversary.Config{AuthorFamily: ao.AuthorFamily, CatalogResults: slices.Clone(p.Attacks)},
		adversaryCatalog(r.plan, env), in, executor{r: r, plan: r.plan, env: env})
	if err != nil {
		return err
	}
	p.Attacks = append(p.Attacks, res.Attacks...)
	p.Runs = append(p.Runs, res.Runs...)
	early := false
	for _, ev := range res.Events {
		switch ev.Type {
		case adversary.EventRunNotExecuted:
			r.notChecked = append(r.notChecked, proof.NotChecked{What: "adversary run " + ev.Subject + " not executed", Why: ev.Detail})
		case adversary.EventError, adversary.EventBudgetExceeded, adversary.EventPromptRefused, adversary.EventIncomplete:
			if !early { // informational, once: the adversary is opt-in and never decides the verdict
				early = true
				r.notChecked = append(r.notChecked, proof.NotChecked{What: "adversary ended early (" + ev.Type + ")", Why: ev.Detail})
			}
		}
	}
	for _, ev := range res.Events {
		subject := ev.Subject
		if subject == "" {
			subject = "adversary"
		}
		now := attack.Ts(time.Now())
		one := proof.Number("1")
		id := r.b.add(proof.Observation{Type: ev.Type, Subject: subject, Value: &one, ScheduledAt: now, StartedAt: now, SHA: attack.SHA(ev.Detail)})
		r.warnings = append(r.warnings, proof.Warning{What: ev.Type + ": " + ev.Detail, Evidence: []string{id}})
	}
	return nil
}

// captureDDL records the touched tables' columns (name and type) for the model input.
func (r *run) captureDDL(ctx context.Context, c *pgx.Conn) {
	var b strings.Builder
	for _, tbl := range r.plan.Subjects() {
		schemaName, name := "public", tbl
		if i := strings.IndexByte(tbl, '.'); i >= 0 {
			schemaName, name = tbl[:i], tbl[i+1:]
		}
		rows, err := c.Query(ctx, `SELECT column_name, data_type, is_nullable FROM information_schema.columns
			WHERE table_schema = $1 AND table_name = $2 ORDER BY ordinal_position`, schemaName, name)
		if err != nil {
			continue
		}
		var cols []string
		for rows.Next() {
			var col, typ, null string
			if rows.Scan(&col, &typ, &null) == nil {
				def := col + " " + typ
				if null == "NO" {
					def += " NOT NULL"
				}
				cols = append(cols, def)
			}
		}
		rows.Close()
		fmt.Fprintf(&b, "CREATE TABLE %s (%s);\n", tbl, strings.Join(cols, ", "))
	}
	r.ddl = b.String()
}

// leaseCompleter runs each model call as a step of the rehearsal's clone lease.
type leaseCompleter struct {
	inner adversary.Completer
	r     *run
}

func (c leaseCompleter) ModelFamily() string { return c.inner.ModelFamily() }

func (c leaseCompleter) Complete(ctx context.Context, task string, in llm.Input, schemaName string, schemaJSON []byte) (llm.Completion, error) {
	var out llm.Completion
	var cerr error
	err := c.r.lease.Step(ctx, func(ctx context.Context, _ *pgx.Conn) error {
		out, cerr = c.inner.Complete(ctx, task, in, schemaName, schemaJSON)
		return nil
	})
	if err != nil {
		return llm.Completion{}, err
	}
	return out, cerr
}
