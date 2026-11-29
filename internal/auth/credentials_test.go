package auth

import (
	"context"
	"crypto/sha256"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/pgairlock/pgairlock/internal/policy"
	"github.com/pgairlock/pgairlock/internal/store"
)

func TestPassword_Argon2id(t *testing.T) {
	h, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$") || strings.Contains(h, "correct horse") {
		t.Fatalf("unexpected encoding %q", h)
	}
	h2, _ := HashPassword("correct horse battery staple")
	if h == h2 {
		t.Fatal("salt not random")
	}
	for pw, want := range map[string]bool{"correct horse battery staple": true, "correct horse battery stapl": false, "": false} {
		ok, err := VerifyPassword(h, pw)
		if err != nil || ok != want {
			t.Errorf("VerifyPassword(%q) = %v, %v; want %v", pw, ok, err, want)
		}
	}
	for _, bad := range []string{"", "$argon2i$v=19$m=1,t=1,p=1$AA$AA", "$argon2id$v=19$m=x$AA$AA", "plain"} {
		if _, err := VerifyPassword(bad, "x"); err == nil {
			t.Errorf("malformed hash %q accepted", bad)
		}
	}
	if _, err := HashPassword(""); err == nil {
		t.Fatal("empty password accepted")
	}
}

func TestNewToken_RandomAndHashed(t *testing.T) {
	v1, h1, err := NewToken()
	if err != nil {
		t.Fatal(err)
	}
	v2, h2, _ := NewToken()
	if v1 == v2 || string(h1) == string(h2) {
		t.Fatal("tokens not random")
	}
	if !strings.HasPrefix(v1, TokenPrefix) || len(v1) < len(TokenPrefix)+43 {
		t.Fatalf("token %q too short", v1)
	}
	sum := sha256.Sum256([]byte(v1))
	if string(HashToken(v1)) != string(sum[:]) || string(h1) != string(sum[:]) {
		t.Fatal("token hash is not SHA-256 of the value")
	}
}

func TestTokenExpiry(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		exp time.Time
		ok  bool
	}{
		"in a day":     {now.Add(24 * time.Hour), true},
		"at 90 days":   {now.Add(MaxTokenLifetime), true},
		"over 90 days": {now.Add(MaxTokenLifetime + time.Second), false},
		"in the past":  {now.Add(-time.Second), false},
		"zero":         {time.Time{}, false},
	} {
		if err := ValidateTokenExpiry(tc.exp, now); (err == nil) != tc.ok {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

type fakeTokens map[string]store.Token

func (f fakeTokens) TokenByHash(_ context.Context, h []byte) (store.Token, error) {
	if t, ok := f[string(h)]; ok {
		return t, nil
	}
	return store.Token{}, store.ErrNotFound
}

// Z-AC10 (unit)
func TestToken_ExpiredRevoked401(t *testing.T) {
	now := time.Now()
	revokedAt := now.Add(-time.Minute)
	live, expired, revoked := "pgal_live", "pgal_expired", "pgal_revoked"
	db := fakeTokens{
		string(HashToken(live)):    {ID: 1, OwnerID: 7, ProjectID: 3, Scope: store.ScopeAgentPropose, ExpiresAt: now.Add(time.Hour)},
		string(HashToken(expired)): {ID: 2, OwnerID: 7, ProjectID: 3, Scope: store.ScopeHuman, ExpiresAt: now.Add(-time.Second)},
		string(HashToken(revoked)): {ID: 3, OwnerID: 7, ProjectID: 3, Scope: store.ScopeHuman, ExpiresAt: now.Add(time.Hour), RevokedAt: &revokedAt},
	}
	tok, err := ResolveToken(context.Background(), db, live, now)
	if err != nil || tok.ID != 1 {
		t.Fatalf("live token: %+v %v", tok, err)
	}
	for _, v := range []string{expired, revoked, "pgal_unknown", ""} {
		_, err := ResolveToken(context.Background(), db, v, now)
		if !policy.Refuse(policy.CodeUnauthenticated).Is(err) {
			t.Errorf("%q: %v, want unauthenticated", v, err)
		}
	}
	p := TokenPrincipal(tok, map[int64]string{9: store.RoleDBA})
	if p.Kind != PrincipalToken || !p.IsAgent() || p.UserID != 7 || p.TokenProject != 3 {
		t.Fatalf("principal %+v", p)
	}
}

func TestSessionCookie(t *testing.T) {
	v, h, err := NewSessionToken()
	if err != nil || len(h) != sha256.Size || v == "" {
		t.Fatal(err)
	}
	exp := time.Now().Add(SessionLifetime)
	c := SessionCookie(v, exp)
	if c.Name != SessionCookieName || c.Value != v || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Path != "/" {
		t.Fatalf("cookie %+v", c)
	}
	clear := ClearSessionCookie()
	if clear.MaxAge >= 0 || clear.Value != "" || !clear.HttpOnly {
		t.Fatalf("clear cookie %+v", clear)
	}
}
