package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"

	"github.com/pgairlock/pgairlock/internal/policy"
	"github.com/pgairlock/pgairlock/internal/store"
)

// argon2id parameters (RFC 9106, second recommended option).
const (
	argonTime    = 3
	argonMemory  = 64 * 1024 // KiB
	argonThreads = 4
	argonKeyLen  = 32
	argonSaltLen = 16
)

var b64 = base64.RawStdEncoding

// HashPassword returns a PHC-encoded argon2id hash.
func HashPassword(password string) (string, error) {
	if password == "" {
		return "", errors.New("auth: empty password")
	}
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads,
		b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// VerifyPassword checks password against a hash from HashPassword, in constant time.
func VerifyPassword(encoded, password string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errors.New("auth: not an argon2id hash")
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, errors.New("auth: unsupported argon2 version")
	}
	var m uint32
	var t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil || m == 0 || t == 0 || p == 0 {
		return false, errors.New("auth: bad argon2 parameters")
	}
	salt, err := b64.DecodeString(parts[4])
	if err != nil {
		return false, errors.New("auth: bad salt")
	}
	want, err := b64.DecodeString(parts[5])
	if err != nil || len(want) == 0 {
		return false, errors.New("auth: bad key")
	}
	got := argon2.IDKey([]byte(password), salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// TokenPrefix marks pgairlock API tokens (helps secret scanners).
const TokenPrefix = "pgal_"

// MaxTokenLifetime is the longest allowed token expiry (authz spec placeholder).
const MaxTokenLifetime = 90 * 24 * time.Hour

func random32() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// HashToken is the stored form of a token or session value: SHA-256.
func HashToken(value string) []byte {
	sum := sha256.Sum256([]byte(value))
	return sum[:]
}

// NewToken returns a new API token value (shown once) and its hash (stored).
func NewToken() (value string, hash []byte, err error) {
	r, err := random32()
	if err != nil {
		return "", nil, err
	}
	value = TokenPrefix + r
	return value, HashToken(value), nil
}

// ValidateTokenExpiry requires an expiry in the future and within MaxTokenLifetime.
func ValidateTokenExpiry(expires, now time.Time) error {
	switch {
	case expires.IsZero():
		return errors.New("auth: token expiry is required")
	case !expires.After(now):
		return errors.New("auth: token expiry is in the past")
	case expires.Sub(now) > MaxTokenLifetime:
		return fmt.Errorf("auth: token expiry exceeds %s", MaxTokenLifetime)
	}
	return nil
}

// TokenLookup finds a token by hash (implemented by *store.Store).
type TokenLookup interface {
	TokenByHash(ctx context.Context, hash []byte) (store.Token, error)
}

// ResolveToken authenticates a bearer token. Unknown, expired or revoked →
// unauthenticated (Z-AC10), with no detail about which.
func ResolveToken(ctx context.Context, db TokenLookup, value string, now time.Time) (store.Token, error) {
	if value == "" {
		return store.Token{}, policy.Refuse(policy.CodeUnauthenticated)
	}
	t, err := db.TokenByHash(ctx, HashToken(value))
	if errors.Is(err, store.ErrNotFound) {
		return store.Token{}, policy.Refuse(policy.CodeUnauthenticated)
	}
	if err != nil {
		return store.Token{}, err
	}
	if t.RevokedAt != nil || !t.ExpiresAt.After(now) {
		return store.Token{}, policy.Refuse(policy.CodeUnauthenticated)
	}
	return t, nil
}

// TokenPrincipal builds the principal of an authenticated token with its owner's current roles.
func TokenPrincipal(t store.Token, ownerRoles map[int64]string) Principal {
	return Principal{Kind: PrincipalToken, UserID: t.OwnerID, TokenID: t.ID, TokenProject: t.ProjectID, Scope: t.Scope, Roles: ownerRoles}
}

// Sessions.
const (
	SessionCookieName = "pgairlock_session"
	SessionLifetime   = 12 * time.Hour
	// DefaultSessionIdle ends a session after this long without a request.
	DefaultSessionIdle = 30 * time.Minute
)

// NewSessionToken returns a random session value (cookie) and its hash (stored).
func NewSessionToken() (value string, hash []byte, err error) {
	value, err = random32()
	if err != nil {
		return "", nil, err
	}
	return value, HashToken(value), nil
}

// SessionCookie is the HttpOnly, Secure, SameSite=Strict session cookie.
func SessionCookie(value string, expires time.Time) *http.Cookie {
	return &http.Cookie{Name: SessionCookieName, Value: value, Path: "/", Expires: expires,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode}
}

// ClearSessionCookie deletes the session cookie in the browser.
func ClearSessionCookie() *http.Cookie {
	return &http.Cookie{Name: SessionCookieName, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode}
}

// SessionLookup resolves a session hash to its user (implemented by *store.Store).
type SessionLookup interface {
	SessionUser(ctx context.Context, hash []byte, now time.Time, idle time.Duration) (int64, error)
}

// ResolveSession authenticates a session cookie value → user id, or unauthenticated.
func ResolveSession(ctx context.Context, db SessionLookup, value string, now time.Time, idle time.Duration) (int64, error) {
	if value == "" {
		return 0, policy.Refuse(policy.CodeUnauthenticated)
	}
	uid, err := db.SessionUser(ctx, HashToken(value), now, idle)
	if errors.Is(err, store.ErrNotFound) {
		return 0, policy.Refuse(policy.CodeUnauthenticated)
	}
	return uid, err
}
