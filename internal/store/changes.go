package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/pgairlock/pgairlock/internal/policy"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// Change is a change request row.
type Change struct {
	ExpectedTransformations []proof.Transformation `json:",omitempty"`
	// CreationRequestID is retained only in keyed creation snapshots, for replay diagnostics.
	CreationRequestID string `json:",omitempty"`
	ID                int64
	ProjectID         int64
	TeamID            int64
	Title             string
	Intent            string
	AuthorUser        *int64
	AuthorToken       *int64
	AuthorOwner       int64
	Status            policy.Status
	Version           int64
	ManifestSHA       string
	ProofDigest       string
	UpdatedAt         time.Time
}

// File is a migration file of a change: V (forward) or U (undo).
type File struct {
	Kind          string // "V" | "U"
	Name          string
	Body          []byte
	Transactional bool
}

type ChangeInput struct {
	ExpectedTransformations []proof.Transformation `json:",omitempty"`
	IdempotencyKey          string                 `json:"-"`
	RequestBody             []byte                 `json:"-"` // canonical input before adapter normalization
	ProjectID               int64
	Title                   string
	Intent                  string
	Files                   []File
	Source                  *Source `json:",omitempty"` // instead of Files
}

type Approval struct {
	ID               int64
	ProofDigest      string
	ManifestSHA      string
	InputsRev        int64
	EnvironmentID    int64
	SystemIdentifier string
	FromSchemaSHA    string
	Approver         int64
	Decision         string
	Reason           string
	CreatedAt        time.Time
	SupersededAt     *time.Time
}

const changeCols = `c.id, c.project_id, p.team_id, c.title, c.intent, c.author_user, c.author_token, c.author_owner, c.status,
	c.version, coalesce(c.manifest_sha,''), coalesce(c.proof_digest,''), c.updated_at, c.expected_transformations`

func scanChange(r pgx.Row) (Change, error) {
	var c Change
	var st string
	err := r.Scan(&c.ID, &c.ProjectID, &c.TeamID, &c.Title, &c.Intent, &c.AuthorUser, &c.AuthorToken, &c.AuthorOwner, &st,
		&c.Version, &c.ManifestSHA, &c.ProofDigest, &c.UpdatedAt, &c.ExpectedTransformations)
	c.Status = policy.Status(st)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

func getChange(ctx context.Context, q Querier, crID int64, forUpdate bool) (Change, error) {
	sql := `SELECT ` + changeCols + ` FROM change_requests c JOIN projects p ON p.id = c.project_id
		WHERE c.id = $1 AND c.deleted_at IS NULL AND p.deleted_at IS NULL`
	if forUpdate {
		sql += ` FOR UPDATE OF c`
	}
	return scanChange(q.QueryRow(ctx, sql, crID))
}

// GetChange reads a change request without any visibility check (callers authorize).
func (s *Store) GetChange(ctx context.Context, crID int64) (Change, error) {
	var c Change
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		rev, err := lockProjectOf(ctx, tx, crID)
		if err != nil {
			return err
		}
		c, err = getChange(ctx, tx, crID, true)
		if err != nil || !policy.HasProof(c.Status) {
			return err
		}
		connectionStale, err := staleChangedConnection(ctx, tx, c)
		if err != nil {
			return err
		}
		if connectionStale {
			c, err = getChange(ctx, tx, crID, false)
			return err
		}
		outdated, err := s.proofOutdated(ctx, tx, c, rev)
		if err != nil || !outdated {
			return err
		}
		won, err := markStale(ctx, tx, c)
		if err != nil {
			return err
		}
		if !won {
			return policy.Refuse(policy.CodeProofChanged)
		}
		if err := audit(ctx, tx, Actor{Kind: ActorSystem, Name: "system"}, AuditEntry{
			Action: "change.engine_upgrade", ResourceKind: "change", ResourceID: id(c.ID), ProjectID: &c.ProjectID, TeamID: &c.TeamID, ChangeID: &c.ID,
			BeforeStatus: string(c.Status), AfterStatus: string(policy.Stale), ProofDigest: c.ProofDigest, Reason: "engine_upgrade",
		}); err != nil {
			return err
		}
		c, err = getChange(ctx, tx, crID, false)
		return err
	})
	return c, err
}

func validateFiles(files []File) error {
	seen := map[string]bool{}
	hasV := false
	for _, f := range files {
		if f.Kind != "V" && f.Kind != "U" {
			return fmt.Errorf("store: file kind must be V or U, got %q", f.Kind)
		}
		if seen[f.Kind] {
			return fmt.Errorf("store: more than one %s file", f.Kind)
		}
		seen[f.Kind] = true
		hasV = hasV || f.Kind == "V"
	}
	if !hasV {
		return errors.New("store: a change needs a V file")
	}
	return nil
}

func writeFiles(ctx context.Context, tx pgx.Tx, crID int64, files []File) error {
	if _, err := tx.Exec(ctx, `DELETE FROM migration_files WHERE cr_id = $1`, crID); err != nil {
		return err
	}
	for _, f := range files {
		if _, err := tx.Exec(ctx, `INSERT INTO migration_files (cr_id, kind, name, sha, transactional, body)
			VALUES ($1,$2,$3,$4,$5,$6)`, crID, f.Kind, f.Name, proof.FileSHA(f.Body), f.Transactional, f.Body); err != nil {
			return err
		}
	}
	return nil
}

// CreateChange creates a draft. The author is the user, or the token and its owner.
func (s *Store) CreateChange(ctx context.Context, a Actor, in ChangeInput) (Change, error) {
	if err := proof.ValidateTransformations(in.ExpectedTransformations); err != nil {
		return Change{}, err
	}
	if err := validateInput(in.Files, in.Source); err != nil {
		return Change{}, err
	}
	if a.Kind != ActorUser && a.Kind != ActorToken {
		return Change{}, errors.New("store: only users and tokens author changes")
	}
	var c Change
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		// Serialize with project deletion before inserting a new live change.
		var projectID int64
		err := tx.QueryRow(ctx, `SELECT id FROM projects WHERE id=$1 AND deleted_at IS NULL FOR SHARE`, in.ProjectID).Scan(&projectID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		// Reserve the existing table's unique key in the creation transaction.
		// ON CONFLICT waits for a concurrent creator to commit or roll back.
		route := fmt.Sprintf("POST /projects/%d/changes", in.ProjectID)
		owner := fmt.Sprintf("user:%d", a.UserID)
		if in.IdempotencyKey != "" {
			body := in.RequestBody
			if body == nil {
				var err error
				body, err = proof.CanonicalJSON(in)
				if err != nil {
					return err
				}
			}
			bodySHA := fmt.Sprintf("%x", sha256.Sum256(body))
			tag, err := tx.Exec(ctx, `INSERT INTO idempotency_keys (actor, route, key, body_sha, response)
				VALUES ($1,$2,$3,$4,'null') ON CONFLICT (actor, route, key) DO NOTHING`, owner, route, in.IdempotencyKey, bodySHA)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				var rec policy.IdempotencyRecord
				if err := tx.QueryRow(ctx, `SELECT body_sha, response FROM idempotency_keys
					WHERE actor=$1 AND route=$2 AND key=$3`, owner, route, in.IdempotencyKey).Scan(&rec.BodySHA, &rec.Response); err != nil {
					return err
				}
				if _, err := policy.Idempotency(&rec, bodySHA); err != nil {
					return &policy.Error{Code: policy.CodeIdempotencyKeyReused, HTTP: 409}
				}
				if err := json.Unmarshal(rec.Response, &c); err != nil {
					return err
				}
				if c.ID == 0 {
					return errors.New("store: unusable create-change idempotency record")
				}
				return nil
			}
		}
		var user, token *int64
		if a.Kind == ActorToken {
			token = nullable(a.TokenID)
		} else {
			user = nullable(a.UserID)
		}
		var crID int64
		if err := tx.QueryRow(ctx, `INSERT INTO change_requests (project_id, title, intent, author_user, author_token, author_owner, expected_transformations)
			VALUES ($1,$2,$3,$4,$5,$6,coalesce($7::jsonb, '[]'::jsonb)) RETURNING id`, in.ProjectID, in.Title, in.Intent, user, token, a.UserID, in.ExpectedTransformations).Scan(&crID); err != nil {
			return err
		}
		if in.Source != nil {
			err = writeSource(ctx, tx, crID, *in.Source)
		} else {
			err = writeFiles(ctx, tx, crID, in.Files)
		}
		if err != nil {
			return err
		}
		if c, err = getChange(ctx, tx, crID, false); err != nil {
			return err
		}
		if err := audit(ctx, tx, a, AuditEntry{Action: "change.create", ResourceKind: "change", ResourceID: id(crID),
			ProjectID: &c.ProjectID, TeamID: &c.TeamID, ChangeID: &crID, AfterStatus: string(c.Status)}); err != nil {
			return err
		}
		if in.IdempotencyKey != "" {
			c.CreationRequestID = a.RequestID
			response, err := json.Marshal(c)
			if err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `UPDATE idempotency_keys SET response=$4 WHERE actor=$1 AND route=$2 AND key=$3`, owner, route, in.IdempotencyKey, response)
			return err
		}
		return nil
	})
	return c, err
}

// lockProjectOf takes the project row of a change FOR SHARE and returns its
// inputs_rev. Lock order everywhere: project row, then change request rows.
func lockProjectOf(ctx context.Context, tx pgx.Tx, crID int64) (int64, error) {
	var rev int64
	err := tx.QueryRow(ctx, `SELECT p.inputs_rev FROM projects p WHERE p.id =
		(SELECT project_id FROM change_requests WHERE id = $1) AND p.deleted_at IS NULL FOR SHARE OF p`, crID).Scan(&rev)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	return rev, err
}

// transition applies a non-decision action to a locked change request, with
// optimistic version check, and invalidates proofs/approvals when it goes stale.
func (s *Store) transition(ctx context.Context, a Actor, crID, expectedVersion int64, act policy.Action,
	verdict proof.Verdict, before func(tx pgx.Tx, c Change, inputsRev int64) error, after func(tx pgx.Tx, c *Change) error) (Change, error) {
	var out Change
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		inputsRev, err := lockProjectOf(ctx, tx, crID)
		if err != nil {
			return err
		}
		c, err := getChange(ctx, tx, crID, true)
		if err != nil {
			return err
		}
		if c.Version != expectedVersion {
			return policy.Refuse(policy.CodeProofChanged)
		}
		to, err := policy.Next(c.Status, act, verdict)
		if err != nil {
			return err
		}
		if before != nil {
			if err := before(tx, c, inputsRev); err != nil {
				return err
			}
		}
		if to == policy.Stale && c.Status != policy.Stale {
			won, err := markStale(ctx, tx, c)
			if err != nil {
				return err
			}
			if !won {
				return policy.Refuse(policy.CodeProofChanged)
			}
		} else {
			tag, err := tx.Exec(ctx, `UPDATE change_requests SET status = $2, version = version + 1, updated_at = now()
				WHERE id = $1 AND status = $3 AND version = $4`, crID, string(to), string(c.Status), c.Version)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return policy.Refuse(policy.CodeProofChanged)
			}
		}
		from := c.Status
		c.Status, c.Version = to, c.Version+1
		if after != nil {
			if err := after(tx, &c); err != nil {
				return err
			}
		}
		out = c
		return audit(ctx, tx, a, AuditEntry{Action: "change." + string(act), ResourceKind: "change", ResourceID: id(crID),
			ProjectID: &c.ProjectID, TeamID: &c.TeamID, ChangeID: &crID, BeforeStatus: string(from),
			AfterStatus: string(to), ProofDigest: c.ProofDigest})
	})
	return out, err
}

// EditChange replaces the files (P-AC20: before a proof → draft; after → stale).
func (s *Store) EditChange(ctx context.Context, a Actor, crID, expectedVersion int64, files []File) (Change, error) {
	if err := validateFiles(files); err != nil {
		return Change{}, err
	}
	return s.transition(ctx, a, crID, expectedVersion, policy.Edit, "",
		func(tx pgx.Tx, c Change, _ int64) error {
			if src, err := readSource(ctx, tx, crID); err != nil || src != nil {
				return errors.Join(err, errSourceChange)
			}
			return writeFiles(ctx, tx, crID, files)
		}, nil)
}

// LintChange records a lint pass (the linter itself runs in the engine).
func (s *Store) LintChange(ctx context.Context, a Actor, crID, expectedVersion int64) (Change, error) {
	return s.transition(ctx, a, crID, expectedVersion, policy.Lint, "", nil, nil)
}

// markStale is the stale write (approval spec): a compare-and-swap on the
// loaded status, version and proof identity that, when it wins, supersedes the
// change's live approvals and marks its proofs stale. It reports whether it won.
func markStale(ctx context.Context, tx pgx.Tx, loaded Change) (bool, error) {
	tag, err := tx.Exec(ctx, `UPDATE change_requests SET status = 'stale', version = version + 1, updated_at = now()
		WHERE id = $1 AND status = $2 AND version = $3 AND proof_digest IS NOT DISTINCT FROM $4`,
		loaded.ID, string(loaded.Status), loaded.Version, emptyNil(loaded.ProofDigest))
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	return true, invalidate(ctx, tx, loaded.ID)
}

// invalidate marks the change's proofs stale and supersedes its approvals.
func invalidate(ctx context.Context, tx pgx.Tx, crID int64) error {
	if _, err := tx.Exec(ctx, `UPDATE proofs SET stale_at = now() WHERE cr_id = $1 AND stale_at IS NULL`, crID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE approvals SET superseded_at = now() WHERE cr_id = $1 AND superseded_at IS NULL`, crID)
	return err
}

// mutateInputs runs a manifest-input mutation: it locks the project row FOR
// UPDATE, applies fn, increments inputs_rev and makes every change with a
// proof stale.
func (s *Store) mutateInputs(ctx context.Context, tx pgx.Tx, a Actor, projectID int64, action string, fn func() error) error {
	var teamID int64
	if err := tx.QueryRow(ctx, `SELECT team_id FROM projects WHERE id = $1 FOR UPDATE`, projectID).Scan(&teamID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if err := fn(); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE projects SET inputs_rev = inputs_rev + 1 WHERE id = $1`, projectID); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT id, status, version, coalesce(proof_digest, '') FROM change_requests
		WHERE project_id = $1 AND deleted_at IS NULL FOR UPDATE`, projectID)
	if err != nil {
		return err
	}
	var list []Change
	for rows.Next() {
		var c Change
		var st string
		if err := rows.Scan(&c.ID, &st, &c.Version, &c.ProofDigest); err != nil {
			rows.Close()
			return err
		}
		c.Status = policy.Status(st)
		list = append(list, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, c := range list {
		to, err := policy.Next(c.Status, policy.InputsChanged, "")
		if err != nil || to == c.Status {
			continue
		}
		won, err := markStale(ctx, tx, c)
		if err != nil {
			return err
		}
		if !won { // cannot happen while the rows are locked; refuse rather than skip silently
			return policy.Refuse(policy.CodeProofChanged)
		}
		crID := c.ID
		if err := audit(ctx, tx, Actor{Kind: ActorSystem, Name: "system", RequestID: a.RequestID}, AuditEntry{
			Action: "change.inputs_changed", ResourceKind: "change", ResourceID: id(crID), ProjectID: &projectID,
			TeamID: &teamID, ChangeID: &crID, BeforeStatus: string(c.Status), AfterStatus: string(to)}); err != nil {
			return err
		}
	}
	return audit(ctx, tx, a, AuditEntry{Action: action, ResourceKind: "project", ResourceID: id(projectID),
		ProjectID: &projectID, TeamID: &teamID})
}

// CurrentManifest returns base with the store-held inputs of the change
// (migration files, budget values for the invariants base lists) and the
// engine overlay applied. Rehearsals record it; approval recomputes it (R04).
func (s *Store) CurrentManifest(ctx context.Context, crID int64, base proof.Manifest) (proof.Manifest, error) {
	c, err := getChange(ctx, s.pool, crID, false)
	if err != nil {
		return proof.Manifest{}, err
	}
	return s.currentManifest(ctx, s.pool, c, base)
}

func (s *Store) currentManifest(ctx context.Context, q Querier, c Change, base proof.Manifest) (proof.Manifest, error) {
	m := base
	m.ExpectedTransformations = c.ExpectedTransformations
	m.Schema = proof.SchemaManifestV1
	m.Source, m.Segments, m.ScriptSHA = nil, nil, ""
	src, err := readSource(ctx, q, c.ID)
	if err != nil {
		return m, err
	}
	if src != nil {
		sourceManifest(&m, *src)
	}
	rows, err := q.Query(ctx, `SELECT kind, name, sha, transactional FROM migration_files WHERE cr_id = $1
		ORDER BY CASE kind WHEN 'V' THEN 0 ELSE 1 END`, c.ID)
	if err != nil {
		return m, err
	}
	m.Files, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (proof.ManifestFile, error) {
		var f proof.ManifestFile
		var kind string
		err := r.Scan(&kind, &f.Name, &f.SHA, &f.Transactional)
		f.Role = proof.RoleForward
		if kind == "U" {
			f.Role = proof.RoleUndo
		}
		return f, err
	})
	if err != nil {
		return m, err
	}
	if src != nil {
		m.Files = nil
	}
	cur, err := budgets(ctx, q, c.ProjectID)
	if err != nil {
		return m, err
	}
	// Every budget invariant the engine lists keeps the engine's value (its
	// default policy) unless the project configured that budget, which then
	// wins. Dropping an unconfigured budget would leave the proof evaluated
	// against a value the manifest does not record.
	m.Budgets = make(map[string]int64, len(base.Budgets))
	for k, def := range base.Budgets {
		if v, ok := cur[k]; ok {
			m.Budgets[k] = v
		} else {
			m.Budgets[k] = def
		}
	}
	if s.engineVersion != "" {
		m.EngineVersion = s.engineVersion
	}
	if s.opts.EngineOverlay != nil {
		s.opts.EngineOverlay(&m)
	}
	return m, nil
}

// RecordProof stores the proof of a rehearsal and moves the change to
// rehearsed_<verdict>. The verdict, digest and manifest sha are recomputed by
// code and must match the proof; the manifest must equal the current one.
func (s *Store) RecordProof(ctx context.Context, a Actor, crID, expectedVersion int64, p proof.Proof, m proof.Manifest) (Change, error) {
	verdict := proof.ComputeVerdict(p)
	if verdict != p.Verdict {
		return Change{}, fmt.Errorf("store: proof verdict %s, computed %s", p.Verdict, verdict)
	}
	if err := errors.Join(proof.ValidateAINotes(p), proof.ValidateObservations(p)); err != nil {
		return Change{}, err
	}
	digest, err := proof.Digest(p)
	if err != nil {
		return Change{}, err
	}
	if digest != p.ProofDigest {
		return Change{}, errors.New("store: proof_digest does not match the proof")
	}
	mSHA, err := m.ManifestSHA()
	if err != nil {
		return Change{}, err
	}
	if mSHA != p.ManifestSHA {
		return Change{}, errors.New("store: manifest_sha does not match the manifest")
	}
	pj, _ := json.Marshal(p)
	mj, _ := json.Marshal(m)
	var inputsRev int64
	return s.transition(ctx, a, crID, expectedVersion, policy.Rehearse, verdict,
		func(tx pgx.Tx, c Change, rev int64) error {
			inputsRev = rev
			cur, err := s.currentManifest(ctx, tx, c, m)
			if err != nil {
				return err
			}
			if curSHA, _ := cur.ManifestSHA(); curSHA != mSHA {
				return policy.Refuse(policy.CodeProofStale)
			}
			// The proof (and so the digest an approval binds to) must describe
			// exactly the change's current files: names and sha256.
			if !sameFiles(p.Change.Files, cur.Files) {
				return errors.New("store: the proof's change files (names and sha256) do not match the change's current files")
			}
			// A source change: the proof is v2 and describes exactly the current script.
			if (cur.Schema == proof.SchemaManifestV2) != (p.Schema == proof.SchemaProofV2) ||
				(cur.Schema == proof.SchemaManifestV2 && (cur.ScriptSHA == "" || p.Change.ScriptSHA != cur.ScriptSHA)) {
				return errors.New("store: the proof's script (schema version and script_sha) does not match the change's current migration source")
			}
			// The verdict is computed from the proof's budgets and trials: they
			// must be the current manifest's, not values the proof brings along.
			if err := evaluatedWithManifest(p, cur); err != nil {
				return err
			}
			return invalidate(ctx, tx, crID) // the previous proof is superseded
		},
		func(tx pgx.Tx, c *Change) error {
			var proofID int64
			if err := tx.QueryRow(ctx, `INSERT INTO proofs (cr_id, cr_version, proof_digest, manifest_sha, manifest, verdict,
				json, inputs_rev, source_schema_sha) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id`,
				crID, c.Version, digest, mSHA, mj, string(verdict), pj, inputsRev, m.GoldenSchemaSHA).Scan(&proofID); err != nil {
				return err
			}
			for _, o := range p.Observations {
				oj, _ := json.Marshal(o)
				if _, err := tx.Exec(ctx, `INSERT INTO observations (proof_id, obs_id, json) VALUES ($1,$2,$3)`, proofID, o.ID, oj); err != nil {
					return err
				}
			}
			if _, err := tx.Exec(ctx, `UPDATE change_requests SET manifest_sha = $2, proof_digest = $3 WHERE id = $1`,
				crID, mSHA, digest); err != nil {
				return err
			}
			c.ManifestSHA, c.ProofDigest = mSHA, digest
			return nil
		})
}

// ProofVerdict returns the stored verdict of a proof.
func (s *Store) ProofVerdict(ctx context.Context, digest string) (proof.Verdict, error) {
	var v string
	err := s.pool.QueryRow(ctx, `SELECT verdict FROM proofs WHERE proof_digest = $1`, digest).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return proof.Verdict(v), err
}

// Approvals returns a change's decision rows, oldest first.
func (s *Store) Approvals(ctx context.Context, crID int64) ([]Approval, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, proof_digest, manifest_sha, inputs_rev, coalesce(environment_id, 0),
		coalesce(system_identifier,''), coalesce(from_schema_sha,''), approver, decision, coalesce(reason,''), created_at,
		superseded_at FROM approvals WHERE cr_id = $1 ORDER BY id`, crID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Approval, error) {
		var a Approval
		err := r.Scan(&a.ID, &a.ProofDigest, &a.ManifestSHA, &a.InputsRev, &a.EnvironmentID, &a.SystemIdentifier,
			&a.FromSchemaSHA, &a.Approver, &a.Decision, &a.Reason, &a.CreatedAt, &a.SupersededAt)
		return a, err
	})
}

// sameFiles reports whether a proof's change files are exactly the manifest's
// files: the same names with the same sha256, each name once.
func sameFiles(proofFiles []proof.ChangeFile, manifestFiles []proof.ManifestFile) bool {
	if len(proofFiles) != len(manifestFiles) {
		return false
	}
	want := make(map[string]string, len(manifestFiles))
	for _, f := range manifestFiles {
		want[f.Name] = f.SHA
	}
	seen := map[string]bool{}
	for _, f := range proofFiles {
		sha, ok := want[f.Name]
		if !ok || sha != f.SHA || seen[f.Name] {
			return false
		}
		seen[f.Name] = true
	}
	return true
}

// evaluatedWithManifest checks that the inputs the verdict is computed from
// are the manifest's: every invariant budget equals the manifest budget of
// that invariant (a budget the manifest lacks is refused), and every
// performance trial ran the manifest's workload.
func evaluatedWithManifest(p proof.Proof, m proof.Manifest) error {
	for _, inv := range p.Invariants {
		if inv.BudgetMS == nil {
			continue
		}
		want, ok := m.Budgets[inv.ID]
		if !ok {
			return fmt.Errorf("store: the proof's budget for %s (%d ms) is not in the manifest", inv.ID, *inv.BudgetMS)
		}
		if *inv.BudgetMS != want {
			return fmt.Errorf("store: the proof's budget for %s is %d ms, the manifest's is %d ms", inv.ID, *inv.BudgetMS, want)
		}
	}
	for i, t := range p.Trials {
		if t.Kind == proof.TrialPerformance && t.WorkloadSHA != m.WorkloadSHA {
			return fmt.Errorf("store: trial %d ran workload %s, the manifest's workload is %s", i+1, t.WorkloadSHA, m.WorkloadSHA)
		}
	}
	return nil
}
