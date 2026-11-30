//go:build integration

package store

import (
	"github.com/pgairlock/pgairlock/internal/policy"
	"github.com/pgairlock/pgairlock/pkg/proof"
	"testing"
)

func TestDraftRulesAtStoreBoundary(t *testing.T) {
	for _, remove := range []bool{false, true} {
		t.Run(map[bool]string{false: "metadata", true: "delete"}[remove], func(t *testing.T) {
			f := newFx(t)
			c, err := f.s.CreateChange(f.ctx, userActor(f.D), ChangeInput{ProjectID: f.PA.ID, Title: "draft", Files: []File{vFile}})
			if err != nil {
				t.Fatal(err)
			}
			title := "new title"
			for _, tc := range []struct {
				a    Actor
				want string
			}{
				{userActor(f.BB), policy.CodeNotFound},
				{tokenActor(f.agentOfB), map[bool]string{false: policy.CodeAuthorOrDBARequired, true: policy.CodeScopeDenied}[remove]},
			} {
				if remove {
					err = f.s.DeleteChange(f.ctx, tc.a, c.ID, c.Version)
				} else {
					_, err = f.s.UpdateChangeMeta(f.ctx, tc.a, c.ID, c.Version, ChangeMeta{Title: &title})
				}
				wantCode(t, err, tc.want)
			}
			if remove {
				err = f.s.DeleteChange(f.ctx, userActor(f.B), c.ID, c.Version)
			} else {
				_, err = f.s.UpdateChangeMeta(f.ctx, userActor(f.B), c.ID, c.Version, ChangeMeta{Title: &title})
			}
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestConnectionSameDSNDoesNotRevoke(t *testing.T) {
	f := newFx(t)
	c, p := f.rehearsed(t, userActor(f.D), "green")
	if _, err := f.s.Decide(f.ctx, userActor(f.B), approveReq(c, p, f.envA)); err != nil {
		t.Fatal(err)
	}
	dsn := "postgres://app:s3cret@db.internal:5432/staging" // fixture value; never connected
	if _, n, err := f.s.UpdateConnection(f.ctx, userActor(f.B), f.envA.ID, ConnectionPatch{DSN: &dsn}); err != nil || n != 0 {
		t.Fatalf("same DSN revoked %d: %v", n, err)
	}
	if f.status(t, c.ID) != policy.Approved {
		t.Fatal("same DSN staled approval")
	}
}

func TestDraftHistoryAndVersion(t *testing.T) {
	for _, rejected := range []bool{false, true} {
		t.Run(map[bool]string{false: "linted again", true: "draft again"}[rejected], func(t *testing.T) {
			f := newFx(t)
			c, _ := f.rehearsed(t, userActor(f.D), "green")
			var err error
			if rejected {
				_, err = f.s.Decide(f.ctx, userActor(f.B), DecisionRequest{Action: policy.Reject, ChangeID: c.ID, ExpectedVersion: c.Version, Reason: "revise"})
				if err != nil {
					t.Fatal(err)
				}
				c, err = f.s.GetChange(f.ctx, c.ID)
				if err != nil {
					t.Fatal(err)
				}
				c, err = f.s.EditChange(f.ctx, userActor(f.D), c.ID, c.Version, []File{vFile})
			} else {
				c, err = f.s.EditChange(f.ctx, userActor(f.D), c.ID, c.Version, []File{vFile})
				if err != nil {
					t.Fatal(err)
				}
				c, err = f.s.LintChange(f.ctx, userActor(f.D), c.ID, c.Version)
			}
			if err != nil {
				t.Fatal(err)
			}
			title := "rewrite history"
			_, err = f.s.UpdateChangeMeta(f.ctx, userActor(f.D), c.ID, c.Version, ChangeMeta{Title: &title})
			wantCode(t, err, policy.CodeInvalidTransition)
			wantCode(t, f.s.DeleteChange(f.ctx, userActor(f.B), c.ID, c.Version), policy.CodeInvalidTransition)
		})
	}
}

func TestDraftMetadataAndSoftDelete(t *testing.T) {
	f := newFx(t)
	c, err := f.s.CreateChange(f.ctx, tokenActor(f.agentOfD), ChangeInput{ProjectID: f.PA.ID, Title: "draft", Files: []File{vFile}})
	if err != nil {
		t.Fatal(err)
	}
	c, err = f.s.LintChange(f.ctx, userActor(f.D), c.ID, c.Version)
	if err != nil {
		t.Fatal(err)
	}
	m := f.manifestFor(t, c)
	before, _ := m.ManifestSHA()
	title, intent := "updated", "intent"
	c, err = f.s.UpdateChangeMeta(f.ctx, tokenActor(f.agentOfD), c.ID, c.Version, ChangeMeta{Title: &title, Intent: &intent})
	if err != nil || c.Status != policy.Linted || c.Title != title || c.Intent != intent {
		t.Fatalf("metadata: %+v %v", c, err)
	}
	m = f.manifestFor(t, c)
	after, _ := m.ManifestSHA()
	if before != after {
		t.Fatal("metadata changed manifest")
	}
	wantCode(t, f.s.DeleteChange(f.ctx, userActor(f.D), c.ID, c.Version-1), policy.CodeProofChanged)
	if err := f.s.DeleteChange(f.ctx, userActor(f.D), c.ID, c.Version); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.GetChange(f.ctx, c.ID); err != ErrNotFound {
		t.Fatalf("read deleted: %v", err)
	}
	if _, err := f.s.ChangeFiles(f.ctx, c.ID); err != ErrNotFound {
		t.Fatalf("files of deleted change: %v", err)
	}
	if err := f.s.DeleteChange(f.ctx, userActor(f.D), c.ID, c.Version); err != ErrNotFound {
		t.Fatalf("delete again: %v", err)
	}
	cs, err := f.s.ListChanges(f.ctx, f.PA.ID)
	if err != nil || len(cs) != 0 {
		t.Fatalf("list deleted: %+v %v", cs, err)
	}
	if n := f.auditCount(t, "change.delete", "allowed", c.ID); n != 1 {
		t.Fatalf("delete audit rows: %d", n)
	}
}

func TestConnectionStoreRequiresDBA(t *testing.T) {
	f := newFx(t)
	env := "new name"
	for _, tc := range []struct {
		a    Actor
		code string
	}{
		{userActor(f.BB), policy.CodeNotFound}, {userActor(f.D), policy.CodeRoleRequiredDBA}, {tokenActor(f.agentOfB), policy.CodeScopeDenied},
	} {
		_, _, err := f.s.UpdateConnection(f.ctx, tc.a, f.envA.ID, ConnectionPatch{Env: &env})
		wantCode(t, err, tc.code)
		wantCode(t, f.s.DeleteConnection(f.ctx, tc.a, f.envA.ID), tc.code)
	}
}

func TestConnectionRevokesOnlyLiveBoundApprovals(t *testing.T) {
	f := newFx(t)
	other, err := f.s.CreateConnection(f.ctx, admin, ConnectionInput{ProjectID: f.PA.ID, Env: "other", Kind: KindLabTarget, DSN: "postgres://postgres:lab@127.0.0.1:55432/postgres"})
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]int64{}
	for _, kind := range []string{"green", "amber", "other", "deployed"} {
		verdict := proof.VerdictGreen
		if kind == "amber" {
			verdict = proof.VerdictAmber
		}
		c, p := f.rehearsed(t, userActor(f.D), verdict)
		req := approveReq(c, p, f.envA)
		if kind == "other" {
			req.EnvironmentID = other.ID
		}
		if kind == "amber" {
			req.Action = policy.ApproveWithException
			req.Reason = "A sufficiently long reason"
		}
		if _, err := f.s.Decide(f.ctx, userActor(f.B), req); err != nil {
			t.Fatal(err)
		}
		if kind == "deployed" {
			if _, err := f.s.pool.Exec(f.ctx, `UPDATE change_requests SET status='deployed' WHERE id=$1`, c.ID); err != nil {
				t.Fatal(err)
			}
		}
		ids[kind] = c.ID
	}
	sys := "new system identifier"
	if _, n, err := f.s.UpdateConnection(f.ctx, userActor(f.B), f.envA.ID, ConnectionPatch{SystemIdentifier: &sys}); err != nil || n != 0 {
		t.Fatalf("sys id: %d %v", n, err)
	}
	dsn := "postgres://postgres:lab@127.0.0.1:55432/other"
	if _, n, err := f.s.UpdateConnection(f.ctx, userActor(f.B), f.envA.ID, ConnectionPatch{DSN: &dsn}); err != nil || n != 2 {
		t.Fatalf("dsn: %d %v", n, err)
	}
	for kind, id := range ids {
		want := policy.Stale
		if kind == "other" {
			want = policy.Approved
		}
		if kind == "deployed" {
			want = policy.Deployed
		}
		if got := f.status(t, id); got != want {
			t.Errorf("%s: %s want %s", kind, got, want)
		}
		aps, err := f.s.Approvals(f.ctx, id)
		if err != nil || len(aps) != 1 {
			t.Fatalf("approvals: %+v %v", aps, err)
		}
		if (aps[0].SupersededAt != nil) != (want == policy.Stale) {
			t.Fatalf("%s supersession: %+v", kind, aps)
		}
		if kind != "other" && aps[0].SystemIdentifier == sys {
			t.Fatal("rewrote recorded system identifier")
		}
	}
	wantCode(t, f.s.DeleteConnection(f.ctx, userActor(f.B), f.envA.ID), policy.CodeConnectionInUse)
}
