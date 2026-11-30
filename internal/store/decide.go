package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/pgairlock/pgairlock/internal/policy"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// DecisionRequest is what the DBA saw and decided (approval spec, "Binding").
type DecisionRequest struct {
	Action                policy.Action `json:"action"` // Approve | ApproveWithException | Reject
	ChangeID              int64         `json:"change_id"`
	ProofDigest           string        `json:"proof_digest,omitempty"`
	ManifestSHA           string        `json:"manifest_sha,omitempty"`
	EnvironmentID         int64         `json:"environment_id,omitempty"`
	ExpectedFromSchemaSHA string        `json:"expected_from_schema_sha,omitempty"`
	ExpectedVersion       int64         `json:"expected_version"`
	Reason                string        `json:"reason,omitempty"`
	Comment               string        `json:"comment,omitempty"`
	IdempotencyKey        string        `json:"-"`
}

// DecisionResult is the outcome of an accepted decision.
type DecisionResult struct {
	ChangeID   int64         `json:"change_id"`
	Status     policy.Status `json:"status"`
	Version    int64         `json:"version"`
	ApprovalID int64         `json:"approval_id"`
}

// Decide runs DecideTx in its own transaction. Policy refusals are committed
// (their audit entry, a proof_stale status change, the idempotency record);
// any other error rolls back.
func (s *Store) Decide(ctx context.Context, a Actor, req DecisionRequest) (DecisionResult, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return DecisionResult{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	res, err := s.DecideTx(ctx, tx, a, req)
	var pe *policy.Error
	if err != nil && !errors.As(err, &pe) {
		return DecisionResult{}, err
	}
	if cerr := tx.Commit(ctx); cerr != nil {
		return DecisionResult{}, cerr
	}
	return res, err
}

// DecisionRoute is the concrete route an idempotency key is scoped to, the
// same for every adapter: e.g. "POST /changes/42/approve".
func DecisionRoute(act policy.Action, changeID int64) string {
	path := map[policy.Action]string{policy.Approve: "approve", policy.ApproveWithException: "approve-with-exception",
		policy.Reject: "reject"}[act]
	if path == "" {
		path = string(act)
	}
	return fmt.Sprintf("POST /changes/%d/%s", changeID, path)
}

// idemOutcome is what an idempotency key stores: a result or a refusal code.
type idemOutcome struct {
	Pending bool            `json:"pending,omitempty"`
	Result  *DecisionResult `json:"result,omitempty"`
	Code    string          `json:"code,omitempty"`
}

// DecideTx applies approve, approve with exception or reject inside tx.
func (s *Store) DecideTx(ctx context.Context, tx pgx.Tx, a Actor, req DecisionRequest) (DecisionResult, error) {
	if req.IdempotencyKey == "" {
		return s.decide(ctx, tx, a, req)
	}
	body, err := proof.CanonicalJSON(req)
	if err != nil {
		return DecisionResult{}, err
	}
	sum := sha256.Sum256(body)
	bodySHA := hex.EncodeToString(sum[:])
	route := DecisionRoute(req.Action, req.ChangeID)
	pending, _ := json.Marshal(idemOutcome{Pending: true})
	tag, err := tx.Exec(ctx, `INSERT INTO idempotency_keys (actor, key, route, body_sha, response)
		VALUES ($1,$2,$3,$4,$5) ON CONFLICT (actor, route, key) DO NOTHING`, a.principal(), req.IdempotencyKey, route, bodySHA, pending)
	if err != nil {
		return DecisionResult{}, err
	}
	if tag.RowsAffected() == 0 { // key seen before (a concurrent first use waits on the insert above)
		var rec policy.IdempotencyRecord
		if err := tx.QueryRow(ctx, `SELECT body_sha, response FROM idempotency_keys WHERE actor = $1 AND route = $3 AND key = $2`,
			a.principal(), req.IdempotencyKey, route).Scan(&rec.BodySHA, &rec.Response); err != nil {
			return DecisionResult{}, err
		}
		if _, err := policy.Idempotency(&rec, bodySHA); err != nil {
			return DecisionResult{}, err
		}
		var out idemOutcome
		if err := json.Unmarshal(rec.Response, &out); err != nil || out.Pending {
			return DecisionResult{}, fmt.Errorf("store: idempotency record unusable: %v", err)
		}
		if out.Code != "" {
			return DecisionResult{}, policy.Refuse(out.Code)
		}
		return *out.Result, nil
	}
	res, derr := s.decide(ctx, tx, a, req)
	out := idemOutcome{Result: &res}
	var pe *policy.Error
	switch {
	case errors.As(derr, &pe):
		out = idemOutcome{Code: pe.Code}
	case derr != nil:
		return res, derr // rolled back; the key is not kept
	}
	stored, _ := json.Marshal(out)
	if _, err := tx.Exec(ctx, `UPDATE idempotency_keys SET response = $3 WHERE actor = $1 AND key = $2 AND route = $4`,
		a.principal(), req.IdempotencyKey, stored, route); err != nil {
		return res, err
	}
	return res, derr
}

type proofRow struct {
	inputsRev       int64
	manifestSHA     string
	manifest        proof.Manifest
	sourceSchemaSHA string
}

func (s *Store) decide(ctx context.Context, tx pgx.Tx, a Actor, req DecisionRequest) (DecisionResult, error) {
	act := req.Action
	c, err := getChange(ctx, tx, req.ChangeID, false)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return DecisionResult{}, err
	}
	found := err == nil

	var role string
	if found && (a.Kind == ActorUser || a.Kind == ActorToken) {
		err := tx.QueryRow(ctx, `SELECT m.role FROM memberships m JOIN users u ON u.id = m.user_id
			WHERE m.user_id = $1 AND m.team_id = $2 AND u.disabled_at IS NULL`, a.UserID, c.TeamID).Scan(&role)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return DecisionResult{}, err
		}
	}
	visible := found && role != "" && (a.Kind != ActorToken || a.TokenProject == c.ProjectID)
	facts := policy.DecisionFacts{
		Visible:    visible,
		AgentToken: a.Kind == ActorToken && a.Agent,
		IsDBA:      role == RoleDBA,
		IsAuthor:   c.AuthorOwner == a.UserID,
		Status:     c.Status,
		Reason:     req.Reason,
	}
	deny := func(perr *policy.Error) (DecisionResult, error) {
		if !found {
			return DecisionResult{}, perr // nothing to attach the entry to; not_found never reveals existence
		}
		if err := audit(ctx, tx, a, AuditEntry{Action: string(act), ResourceKind: "change", ResourceID: id(c.ID),
			ProjectID: &c.ProjectID, TeamID: &c.TeamID, ChangeID: &c.ID, BeforeStatus: string(c.Status),
			ProofDigest: req.ProofDigest, Reason: req.Reason, Result: "denied", ErrorCode: perr.Code}); err != nil {
			return DecisionResult{}, err
		}
		return DecisionResult{}, perr
	}
	if err := policy.CheckDecision(act, facts); err != nil {
		return deny(err.(*policy.Error))
	}
	if s.hookAfterRead != nil {
		s.hookAfterRead()
	}

	// Manifest-input revision lock: serializes with input mutations of this project.
	var projectRev int64
	if err := tx.QueryRow(ctx, `SELECT inputs_rev FROM projects WHERE id = $1 FOR SHARE`, c.ProjectID).Scan(&projectRev); err != nil {
		return DecisionResult{}, err
	}
	var pr proofRow
	var mj []byte
	if err := tx.QueryRow(ctx, `SELECT inputs_rev, manifest_sha, manifest, source_schema_sha FROM proofs
		WHERE cr_id = $1 AND proof_digest = $2`, c.ID, c.ProofDigest).Scan(&pr.inputsRev, &pr.manifestSHA, &mj, &pr.sourceSchemaSHA); err != nil {
		return DecisionResult{}, fmt.Errorf("store: proof of %s change %d: %w", c.Status, c.ID, err)
	}
	if err := json.Unmarshal(mj, &pr.manifest); err != nil {
		return DecisionResult{}, err
	}

	var sysID string
	var connectionRevision int64
	if act != policy.Reject {
		err := tx.QueryRow(ctx, `SELECT coalesce(system_identifier, ''), dsn_revision FROM connections
			WHERE id = $1 AND project_id = $2 AND kind IN ('lab_target', 'other')`, req.EnvironmentID, c.ProjectID).Scan(&sysID, &connectionRevision)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return DecisionResult{}, err
		}
		if perr := policy.CheckBinding(err == nil, req.ExpectedFromSchemaSHA, pr.sourceSchemaSHA); perr != nil {
			return deny(perr.(*policy.Error))
		}
		cur, err := s.currentManifest(ctx, tx, c, pr.manifest)
		if err != nil {
			return DecisionResult{}, err
		}
		curSHA, err := cur.ManifestSHA()
		if err != nil {
			return DecisionResult{}, err
		}
		if perr := policy.CheckFresh(pr.inputsRev, projectRev, curSHA, pr.manifestSHA); perr != nil {
			won, err := markStale(ctx, tx, c)
			if err != nil {
				return DecisionResult{}, err
			}
			if !won { // another write committed since the read (P-AC23)
				return deny(policy.Refuse(policy.CodeProofChanged))
			}
			if err := audit(ctx, tx, Actor{Kind: ActorSystem, Name: "system", RequestID: a.RequestID}, AuditEntry{
				Action: "change.inputs_changed", ResourceKind: "change", ResourceID: id(c.ID), ProjectID: &c.ProjectID, TeamID: &c.TeamID, ChangeID: &c.ID,
				BeforeStatus: string(c.Status), AfterStatus: string(policy.Stale), ProofDigest: c.ProofDigest, Reason: "manifest_mismatch",
			}); err != nil {
				return DecisionResult{}, err
			}
			return deny(perr.(*policy.Error))
		}
	}

	seen := policy.Seen{ProofDigest: req.ProofDigest, ManifestSHA: req.ManifestSHA, Version: req.ExpectedVersion}
	if act == policy.Reject { // reject binds to the version only
		seen.ProofDigest, seen.ManifestSHA = c.ProofDigest, c.ManifestSHA
	}
	if perr := policy.CheckSeen(seen, policy.Seen{ProofDigest: c.ProofDigest, ManifestSHA: c.ManifestSHA, Version: c.Version}); perr != nil {
		return deny(perr.(*policy.Error))
	}
	to, err := policy.Next(c.Status, act, "")
	if err != nil {
		return deny(err.(*policy.Error))
	}
	tag, err := tx.Exec(ctx, `UPDATE change_requests SET status = $2, version = version + 1, updated_at = now()
		WHERE id = $1 AND status = $3 AND proof_digest = $4 AND manifest_sha = $5 AND version = $6`,
		c.ID, string(to), string(c.Status), seen.ProofDigest, seen.ManifestSHA, seen.Version)
	if err != nil {
		return DecisionResult{}, err
	}
	if tag.RowsAffected() == 0 {
		return deny(policy.Refuse(policy.CodeProofChanged))
	}

	res := DecisionResult{ChangeID: c.ID, Status: to, Version: c.Version + 1}
	var env *int64
	var sys, from *string
	if act != policy.Reject {
		env, sys, from = &req.EnvironmentID, &sysID, &req.ExpectedFromSchemaSHA
	}
	if err := tx.QueryRow(ctx, `INSERT INTO approvals (cr_id, proof_digest, manifest_sha, inputs_rev, environment_id,
		system_identifier, from_schema_sha, approver, decision, reason, connection_revision) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) RETURNING id`,
		c.ID, c.ProofDigest, c.ManifestSHA, pr.inputsRev, env, sys, from, a.UserID, string(to), emptyNil(req.Reason), connectionRevision).
		Scan(&res.ApprovalID); err != nil {
		return DecisionResult{}, err
	}
	reason := req.Reason
	if reason == "" {
		reason = req.Comment
	}
	if err := audit(ctx, tx, a, AuditEntry{Action: string(act), ResourceKind: "change", ResourceID: id(c.ID),
		ProjectID: &c.ProjectID, TeamID: &c.TeamID, ChangeID: &c.ID, BeforeStatus: string(c.Status),
		AfterStatus: string(to), ProofDigest: c.ProofDigest, Reason: reason}); err != nil {
		return DecisionResult{}, err
	}
	return res, nil
}
