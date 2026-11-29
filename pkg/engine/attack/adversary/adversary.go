// Package adversary lets a model choose additional attack runs for a change:
// templates from the registry with typed parameters, nothing else. Required
// catalog attacks always run with their defaults first; the adversary can add
// coverage, never remove it. Statuses come only from the executor (the
// template's invariant over observations). See the attacks-core and
// injection-containment specs.
package adversary

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/pgairlock/pgairlock/pkg/llm"
	"github.com/pgairlock/pgairlock/pkg/llm/sanitize"
	"github.com/pgairlock/pgairlock/pkg/proof"
	"github.com/pgairlock/pgairlock/schema"
)

// Template is a registered attack as the adversary sees it.
type Template struct {
	ID       string
	Summary  string
	Params   json.RawMessage // JSON Schema of this template's parameters (tables from the plan, ranges, enums)
	Defaults proof.AttackParams
	Required bool
	// Invariants are the registered invariant ids by subject (the "table"
	// parameter, "" for a template without one). A template without one is
	// not offered, and a run whose result names another invariant is refused.
	Invariants map[string]string
}

// Planned is one run handed to the engine.
type Planned struct {
	AttackID string // the template id for catalog runs, ADV-<n> for adversary runs
	Template string
	Origin   proof.AttackOrigin
	Params   proof.AttackParams
}

// Executor runs one planned attack on its own clone and returns the code-computed result.
type Executor interface {
	Execute(ctx context.Context, p Planned) (proof.Attack, error)
}

// Completer is the model gateway (*llm.Gateway).
// ErrNotExecuted is returned (wrapped) by an Executor when a run the
// adversary chose could not execute for an environment reason. Run records it
// as an EventRunNotExecuted and continues; any other error ends Run.
var ErrNotExecuted = errors.New("adversary: run not executed")

type Completer interface {
	ModelFamily() string
	Complete(ctx context.Context, task string, in llm.Input, schemaName string, schemaJSON []byte) (llm.Completion, error)
}

type Config struct {
	AuthorFamily string // model family that authored the change; "" = unknown
	MaxRounds    int    // default 3
	// CatalogResults, when non-nil, are the required catalog runs the engine
	// already executed (per subject). Run then does not execute them again,
	// feeds them to the model as previous runs, and returns only the
	// adversary's attacks.
	CatalogResults []proof.Attack
}

// Event becomes an observation (and a warning) in the proof. It never changes a status.
type Event struct {
	Type    string
	Subject string
	Detail  string // inert text
}

const (
	EventInjectionMarker     = "injection_marker_detected"
	EventFileNotSent         = "migration_file_not_sent"
	EventOutputInvalid       = "model_output_invalid"
	EventParamsInvalid       = "attack_params_invalid"
	EventSameFamily          = "adversary_same_family"
	EventAuthorFamilyUnknown = "adversary_author_family_unknown"
	EventBudgetExceeded      = "adversary_budget_exceeded"
	EventPromptRefused       = "prompt_refused"
	EventIncomplete          = "adversary_incomplete"
	EventError               = "adversary_error"
	// EventRunNotExecuted: a run the adversary chose could not execute (the
	// executor returned ErrNotExecuted); the other runs and the proof go on.
	EventRunNotExecuted = "adversary_run_not_executed"
)

// Rejection is a template the model chose not to run, with its (inert) reason.
type Rejection struct {
	Template string
	Reason   string
}

type Result struct {
	Attacks  []proof.Attack
	Runs     []proof.Run
	Events   []Event
	Rejected []Rejection
}

type output struct {
	Round int `json:"round"`
	Runs  []struct {
		Template string `json:"template"`
		Params   []struct {
			Name  string          `json:"name"`
			Value json.RawMessage `json:"value"`
		} `json:"params"`
		Cites []string `json:"cites"`
	} `json:"runs"`
	Rejected []struct {
		Template string `json:"template"`
		Reason   string `json:"reason"`
	} `json:"rejected"`
	Confidence string `json:"confidence"`
}

const outputSchemaName = "adversary-output.v1.json"

// Run executes the required catalog attacks with defaults, then up to
// MaxRounds adversary rounds whose valid runs are executed. g may be nil
// (no model configured).
func Run(ctx context.Context, g Completer, cfg Config, all []Template, in llm.Input, exec Executor) (Result, error) {
	var res Result
	// R08: only template invariants decide. A template without a registered
	// invariant for every subject is not offered, run or accepted.
	var catalog []Template
	for _, t := range all {
		if !registered(t) {
			res.Events = append(res.Events, Event{Type: EventParamsInvalid, Subject: sanitize.Inert(t.ID, 40),
				Detail: "template has no registered invariant; not offered and not executed"})
			if t.Required { // never silently absent: an inconclusive entry per required subject
				res.Attacks = append(res.Attacks, unregisteredRequired(t, cfg.CatalogResults)...)
			}
			continue
		}
		catalog = append(catalog, t)
	}
	byID := map[string]Template{}
	var required []string
	for _, t := range catalog {
		byID[t.ID] = t
		if t.Required {
			required = append(required, t.ID)
		}
	}
	var previous []llm.PreviousRun
	for _, a := range cfg.CatalogResults {
		previous = append(previous, llm.PreviousRun{Template: a.ID, Status: string(a.Status), Evidence: a.Evidence})
	}
	for _, t := range catalog {
		if !t.Required || cfg.CatalogResults != nil {
			continue
		}
		a, err := exec.Execute(ctx, Planned{AttackID: t.ID, Template: t.ID, Origin: proof.OriginCatalog, Params: clone(t.Defaults)})
		if err != nil {
			return res, fmt.Errorf("adversary: catalog %s: %w", t.ID, err)
		}
		a, ev := checkInvariant(t, t.ID, t.Defaults, a)
		if ev != nil {
			res.Events = append(res.Events, *ev)
		}
		res.Attacks = append(res.Attacks, a)
		previous = append(previous, llm.PreviousRun{Template: t.ID, Status: string(a.Status), Evidence: a.Evidence})
	}
	if g == nil {
		return res, nil
	}
	switch fam := g.ModelFamily(); {
	case cfg.AuthorFamily != "" && strings.EqualFold(fam, cfg.AuthorFamily):
		res.Events = append(res.Events, Event{Type: EventSameFamily, Subject: fam, Detail: "the adversary model shares the author's family; skipped"})
		return res, nil
	case cfg.AuthorFamily == "":
		res.Events = append(res.Events, Event{Type: EventAuthorFamilyUnknown, Subject: fam, Detail: "the change author's model family is unknown"})
	}

	// Sanitize what the model will read, record findings; unsafe file names are not sent.
	var files []llm.MigrationText
	for _, m := range in.Migration {
		if !llm.SafeFileName(m.File) {
			res.Events = append(res.Events, Event{Type: EventFileNotSent, Subject: sanitize.Inert(m.File, 80), Detail: "file name outside [A-Za-z0-9._/-]; not sent to the model (not checked by the adversary)"})
			continue
		}
		clean, fs := sanitize.Text(m.File, m.SQL)
		for _, f := range fs {
			res.Events = append(res.Events, Event{Type: EventInjectionMarker, Subject: m.File, Detail: fmt.Sprintf("line %d: %s %s", f.Line, f.Kind, sanitize.Inert(f.Detail, 120))})
		}
		files = append(files, llm.MigrationText{File: m.File, SQL: clean})
	}
	in.Migration = files
	in.Catalog = nil
	for _, t := range catalog {
		in.Catalog = append(in.Catalog, llm.Template{ID: t.ID, Summary: t.Summary, Params: t.Params, Required: t.Required})
	}
	known := map[string]bool{}
	for _, id := range in.Engine.ObservationIDs {
		known[id] = true
	}
	outSchema, err := modelSchema()
	if err != nil {
		return res, err
	}

	rounds := cfg.MaxRounds
	if rounds <= 0 {
		rounds = 3
	}
	considered := map[string]bool{}
	adv := 0
	for round := 1; round <= rounds; round++ {
		in.Engine.Previous = previous
		in.Engine.Missing = missing(required, considered)
		c, err := g.Complete(ctx, "adversary", in, "adversary_output", outSchema)
		if c.Run.Model != "" {
			res.Runs = append(res.Runs, c.Run)
		}
		switch {
		case errors.Is(err, llm.ErrBudgetExceeded):
			res.Events = append(res.Events, Event{Type: EventBudgetExceeded, Detail: sanitize.Inert(err.Error(), 200)})
			return res, nil
		case errors.Is(err, llm.ErrPromptContainsSecret), errors.Is(err, llm.ErrUnsafeFileName):
			res.Events = append(res.Events, Event{Type: EventPromptRefused, Detail: sanitize.Inert(err.Error(), 200)})
			return res, nil
		case errors.Is(err, llm.ErrInvalidOutput):
			res.Events = append(res.Events, Event{Type: EventOutputInvalid, Subject: fmt.Sprintf("round %d", round), Detail: sanitize.Inert(err.Error(), 200)})
			continue
		case err != nil:
			res.Events = append(res.Events, Event{Type: EventError, Detail: sanitize.Inert(err.Error(), 200)})
			return res, nil
		}
		var out output
		dec := json.NewDecoder(bytes.NewReader(c.JSON))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&out); err != nil {
			res.Events = append(res.Events, Event{Type: EventOutputInvalid, Subject: fmt.Sprintf("round %d", round), Detail: sanitize.Inert(err.Error(), 200)})
			continue
		}
		for _, rj := range out.Rejected {
			if _, ok := byID[rj.Template]; !ok {
				res.Events = append(res.Events, Event{Type: EventParamsInvalid, Subject: sanitize.Inert(rj.Template, 40), Detail: "rejected template is not in the catalog"})
				continue
			}
			reason := sanitize.Inert(rj.Reason, 300)
			res.Rejected = append(res.Rejected, Rejection{Template: rj.Template, Reason: reason})
			if strings.TrimSpace(rj.Reason) != "" {
				considered[rj.Template] = true
			}
		}
		for _, r := range out.Runs {
			t, ok := byID[r.Template]
			if !ok {
				res.Events = append(res.Events, Event{Type: EventParamsInvalid, Subject: sanitize.Inert(r.Template, 40), Detail: "template is not in the catalog; not executed"})
				continue
			}
			params, err := toParams(r.Params)
			if err == nil {
				err = validate(t, params)
			}
			if err == nil {
				err = validateCites(r.Cites, known)
			}
			if err != nil {
				res.Events = append(res.Events, Event{Type: EventParamsInvalid, Subject: t.ID, Detail: sanitize.Inert(err.Error(), 200)})
				continue
			}
			adv++
			id := fmt.Sprintf("ADV-%d", adv)
			a, err := exec.Execute(ctx, Planned{AttackID: id, Template: t.ID, Origin: proof.OriginAdversary, Params: params})
			if errors.Is(err, ErrNotExecuted) {
				res.Events = append(res.Events, Event{Type: EventRunNotExecuted, Subject: id, Detail: t.ID + ": " + sanitize.Inert(err.Error(), 200)})
				considered[t.ID] = true
				continue
			}
			if err != nil {
				return res, fmt.Errorf("adversary: %s: %w", t.ID, err)
			}
			a, ev := checkInvariant(t, id, params, a)
			if ev != nil {
				res.Events = append(res.Events, *ev)
			}
			res.Attacks = append(res.Attacks, a)
			previous = append(previous, llm.PreviousRun{Template: t.ID, Status: string(a.Status), Evidence: a.Evidence})
			for _, e := range a.Evidence {
				known[e] = true
			}
			considered[t.ID] = true
		}
		if len(missing(required, considered)) == 0 { // beforeFinish guard
			return res, nil
		}
	}
	res.Events = append(res.Events, Event{Type: EventIncomplete, Detail: "required templates neither run nor rejected with a reason: " +
		strings.Join(missing(required, considered), ", ") + " (they ran with catalog defaults)"})
	return res, nil
}

// schemaSubjects are the subjects a template's parameter schema permits:
// each value of the "table" enum, or "" when the schema has no table. ok is
// false when the schema leaves the table open or does not parse.
func schemaSubjects(t Template) (subjects []string, ok bool) {
	var sch struct {
		Properties map[string]struct {
			Enum []any `json:"enum"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(t.Params, &sch); err != nil {
		return nil, false
	}
	table, has := sch.Properties["table"]
	if !has {
		return []string{""}, true
	}
	if len(table.Enum) == 0 {
		return nil, false
	}
	for _, v := range table.Enum {
		s, isStr := v.(string)
		if !isStr {
			return nil, false
		}
		subjects = append(subjects, s)
	}
	return subjects, true
}

// registered: the template names a non-empty invariant for every subject its
// parameter schema permits. A table the schema leaves open cannot be checked,
// so such a template is not registered either.
func registered(t Template) bool {
	subjects, ok := schemaSubjects(t)
	if !ok {
		return false
	}
	for _, s := range subjects {
		if t.Invariants[s] == "" {
			return false
		}
	}
	return true
}

// unregisteredRequired are the entries of a required template that cannot run
// for want of a registered invariant: one inconclusive catalog attack per
// subject the engine has not already recorded as broke or inconclusive, so
// the proof is never green. A held result does not count: no registered
// invariant decided it.
func unregisteredRequired(t Template, done []proof.Attack) []proof.Attack {
	subjects, ok := schemaSubjects(t)
	if !ok {
		subjects = []string{""}
		if s, isStr := t.Defaults["table"].(string); isStr {
			subjects = []string{s}
		}
	}
	var out []proof.Attack
	for _, s := range subjects {
		recorded := false
		for _, a := range done {
			table, _ := a.Params["table"].(string)
			recorded = recorded || (a.ID == t.ID && table == s && a.Status != proof.AttackHeld)
		}
		if recorded {
			continue
		}
		params := clone(t.Defaults)
		if s != "" {
			params["table"] = s
		}
		inv := t.Invariants[s]
		if inv == "" {
			inv = "unregistered." + t.ID
		}
		out = append(out, proof.Attack{ID: t.ID, Origin: proof.OriginCatalog, Params: params, Status: proof.AttackInconclusive,
			Invariant: inv, Evidence: []string{}, Report: "Required " + t.ID + " was not run: the template has no registered invariant" +
				subjectSuffix(s) + ", so no status can be decided."})
	}
	return out
}

func subjectSuffix(s string) string {
	if s == "" {
		return ""
	}
	return " for " + s
}

// checkInvariant checks that an executed run names the template's registered
// invariant for its subject (the "table" parameter, "" without one). A run
// that does not is not dropped, since dropping it could hide a broke result:
// it is kept with its evidence, a held status becomes inconclusive (its
// status was not decided by that invariant), a broke status stays broke, and
// the event says why.
func checkInvariant(t Template, id string, params proof.AttackParams, a proof.Attack) (proof.Attack, *Event) {
	subject, _ := params["table"].(string)
	want := t.Invariants[subject]
	if want != "" && a.Invariant == want {
		return a, nil
	}
	// Both ids come from code (the executor and the registry), not from the model.
	ev := &Event{Type: EventParamsInvalid, Subject: id, Detail: fmt.Sprintf(
		"%s result names invariant %q, not the registered %q; recorded as not decided by it", t.ID, a.Invariant, want)}
	if a.Status != proof.AttackBroke {
		a.Status = proof.AttackInconclusive
	}
	if a.Invariant == "" {
		a.Invariant = want
	}
	if a.Invariant == "" {
		a.Invariant = "unregistered." + t.ID
	}
	a.Report = strings.TrimSpace(a.Report + " Not decided by the registered invariant " + want + ".")
	return a, ev
}

// modelSchema is adversary-output.v1.json without the identification keywords
// ($schema, $id, title) that strict structured-output modes may reject.
func modelSchema() ([]byte, error) {
	raw, err := schema.Raw(outputSchemaName)
	if err != nil {
		return nil, err
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	delete(doc, "$schema")
	delete(doc, "$id")
	delete(doc, "title")
	return json.Marshal(doc)
}

func missing(required []string, considered map[string]bool) []string {
	var out []string
	for _, id := range required {
		if !considered[id] {
			out = append(out, id)
		}
	}
	return out
}

func clone(p proof.AttackParams) proof.AttackParams {
	out := proof.AttackParams{}
	for k, v := range p {
		out[k] = v
	}
	return out
}

func toParams(list []struct {
	Name  string          `json:"name"`
	Value json.RawMessage `json:"value"`
}) (proof.AttackParams, error) {
	obj := map[string]json.RawMessage{}
	for _, p := range list {
		if _, dup := obj[p.Name]; dup {
			return nil, fmt.Errorf("parameter %q given twice", p.Name)
		}
		obj[p.Name] = p.Value
	}
	b, _ := json.Marshal(obj)
	var ap proof.AttackParams
	if err := json.Unmarshal(b, &ap); err != nil {
		return nil, err
	}
	return ap, nil
}

var sqlLike = regexp.MustCompile(`(?i)(;|--|/\*|\*/|'|"|\$\{|\$[a-z_]|\b(select|insert|update|delete|drop|alter|create|copy|grant|revoke|truncate|execute|call|do|program)\b)`)

// validate checks params against attack-params.v1.json, the template's own
// schema, and refuses anything SQL-like in a string value.
func validate(t Template, params proof.AttackParams) error {
	b, err := json.Marshal(params)
	if err != nil {
		return err
	}
	if err := schema.Validate("attack-params.v1.json", b); err != nil {
		return fmt.Errorf("parameters: %v", err)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(t.Params))
	if err != nil {
		return fmt.Errorf("template schema: %v", err)
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource("mem://"+t.ID+".json", doc); err != nil {
		return err
	}
	sch, err := c.Compile("mem://" + t.ID + ".json")
	if err != nil {
		return err
	}
	inst, _ := jsonschema.UnmarshalJSON(bytes.NewReader(b))
	if err := sch.Validate(inst); err != nil {
		return fmt.Errorf("parameters do not match %s: %v", t.ID, err)
	}
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		for _, s := range stringsIn(params[k]) {
			if sqlLike.MatchString(s) {
				return fmt.Errorf("parameter %s contains SQL-like text", k)
			}
		}
	}
	return nil
}

func stringsIn(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case []any:
		var out []string
		for _, e := range x {
			out = append(out, stringsIn(e)...)
		}
		return out
	}
	return nil
}

var obsID = regexp.MustCompile(`^O-[1-9][0-9]*$`)

func validateCites(cites []string, known map[string]bool) error {
	for _, c := range cites {
		if !obsID.MatchString(c) || !known[c] {
			return fmt.Errorf("cites unknown observation %s", sanitize.Inert(c, 20))
		}
	}
	return nil
}
