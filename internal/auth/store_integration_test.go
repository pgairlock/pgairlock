//go:build integration

package auth

import (
	"context"
	"testing"
	"time"

	"github.com/pgairlock/pgairlock/internal/policy"
	"github.com/pgairlock/pgairlock/internal/store"
	"github.com/pgairlock/pgairlock/internal/store/storetest"
)

func newStore(t *testing.T) (*store.Store, store.User, store.Project) {
	t.Helper()
	ctx := context.Background()
	dsn := storetest.NewDatabase(t)
	if err := store.Migrate(ctx, dsn); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(ctx, dsn, store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	admin := store.Actor{Kind: store.ActorAdminCLI, Name: "admin_cli:test"}
	team, _ := s.CreateTeam(ctx, admin, "a")
	h, _ := HashPassword("pw")
	u, err := s.CreateUser(ctx, admin, "u@a.test", h)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddMember(ctx, admin, u.ID, team.ID, store.RoleDeveloper); err != nil {
		t.Fatal(err)
	}
	p, err := s.CreateProject(ctx, admin, team.ID, "p")
	if err != nil {
		t.Fatal(err)
	}
	return s, u, p
}

// Z-AC10 against the real store.
func TestToken_ExpiredRevoked401_Store(t *testing.T) {
	s, u, p := newStore(t)
	ctx := context.Background()
	value, hash, _ := NewToken()
	tok, err := s.CreateToken(ctx, store.Actor{Kind: store.ActorUser, UserID: u.ID},
		store.TokenInput{OwnerID: u.ID, ProjectID: p.ID, Scope: store.ScopeAgentPropose, Hash: hash, ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveToken(ctx, s, value, time.Now()); err != nil {
		t.Fatalf("live token: %v", err)
	}
	if _, err := ResolveToken(ctx, s, value, time.Now().Add(2*time.Hour)); !policy.Refuse(policy.CodeUnauthenticated).Is(err) {
		t.Fatalf("expired token: %v", err)
	}
	if err := s.RevokeToken(ctx, store.Actor{Kind: store.ActorUser, UserID: u.ID}, tok.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveToken(ctx, s, value, time.Now()); !policy.Refuse(policy.CodeUnauthenticated).Is(err) {
		t.Fatalf("revoked token: %v", err)
	}
	if got, _ := s.TokenByHash(ctx, hash); got.ID != tok.ID {
		t.Fatal("token not stored by its hash")
	}
}

func TestSession_Lifecycle(t *testing.T) {
	s, u, _ := newStore(t)
	ctx := context.Background()
	value, hash, _ := NewSessionToken()
	if err := s.CreateSession(ctx, u.ID, hash, time.Now().Add(SessionLifetime)); err != nil {
		t.Fatal(err)
	}
	uid, err := ResolveSession(ctx, s, value, time.Now())
	if err != nil || uid != u.ID {
		t.Fatalf("session: %d %v", uid, err)
	}
	if _, err := ResolveSession(ctx, s, value, time.Now().Add(SessionLifetime+time.Minute)); !policy.Refuse(policy.CodeUnauthenticated).Is(err) {
		t.Fatalf("expired session: %v", err)
	}
	if err := s.RevokeSession(ctx, hash); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveSession(ctx, s, value, time.Now()); !policy.Refuse(policy.CodeUnauthenticated).Is(err) {
		t.Fatalf("revoked session: %v", err)
	}
	// a disabled user's live session stops working
	v2, h2, _ := NewSessionToken()
	_ = s.CreateSession(ctx, u.ID, h2, time.Now().Add(time.Hour))
	if err := s.DisableUser(ctx, store.Actor{Kind: store.ActorAdminCLI, Name: "admin_cli:test"}, u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveSession(ctx, s, v2, time.Now()); !policy.Refuse(policy.CodeUnauthenticated).Is(err) {
		t.Fatalf("disabled user session: %v", err)
	}
}
