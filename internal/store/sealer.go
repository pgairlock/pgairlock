package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
)

// Sealer encrypts secrets (connection DSNs) at rest.
type Sealer interface {
	Seal(plain []byte) ([]byte, error)
	Open(sealed []byte) ([]byte, error)
}

type aesSealer struct{ aead cipher.AEAD }

// NewAESSealer returns an AES-256-GCM sealer. key must be 32 bytes.
func NewAESSealer(key []byte) (Sealer, error) {
	if len(key) != 32 {
		return nil, errors.New("store: sealer key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return aesSealer{aead}, nil
}

func (s aesSealer) Seal(plain []byte) ([]byte, error) {
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return s.aead.Seal(nonce, nonce, plain, nil), nil
}

func (s aesSealer) Open(sealed []byte) ([]byte, error) {
	n := s.aead.NonceSize()
	if len(sealed) < n {
		return nil, errors.New("store: sealed value too short")
	}
	return s.aead.Open(nil, sealed[:n], sealed[n:], nil)
}

// secretParams are the connection parameters whose values are never shown.
var secretParams = map[string]bool{"password": true, "sslpassword": true}

// MaskDSN returns dsn with every secret parameter replaced by ***. The DSN is
// first parsed by pgconn (the parser that will connect), so only DSNs libpq
// accepts are rebuilt; anything else is not shown at all. The masked form is
// rebuilt with the same grammar: a URL keeps its shape (user info and query
// decoded and re-encoded), a keyword/value DSN is tokenized as libpq does
// (quoted values, backslash escapes, spaces around '=').
func MaskDSN(dsn string) string {
	if _, err := pgconn.ParseConfig(dsn); err != nil {
		return "(DSN not shown: it does not parse)"
	}
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		if m, ok := maskURL(dsn); ok {
			return m
		}
		return "(DSN not shown: it does not parse)"
	}
	if m, ok := maskKeywordValue(dsn); ok {
		return m
	}
	return "(DSN not shown: it does not parse)"
}

const maskedValue = "***"

func maskURL(dsn string) (string, bool) {
	u, err := url.Parse(dsn)
	if err != nil {
		return "", false
	}
	if u.User != nil {
		if _, has := u.User.Password(); has {
			u.User = url.UserPassword(u.User.Username(), maskedValue)
		}
	}
	q := u.Query()
	for k := range q {
		if secretParams[strings.ToLower(k)] {
			q.Set(k, maskedValue)
		}
	}
	u.RawQuery = q.Encode()
	// url escapes '*' in user info and query; the mask is not a secret.
	return strings.ReplaceAll(u.String(), "%2A%2A%2A", maskedValue), true
}

// maskKeywordValue tokenizes a libpq keyword/value connection string
// (keyword = value pairs separated by whitespace; a value is either a
// single-quoted string where \' and \\ are escapes, or a run of non-space
// characters where a backslash escapes the next character) and rebuilds it
// with secret values masked and other values re-quoted when needed.
func maskKeywordValue(s string) (string, bool) {
	var out []string
	i, n := 0, len(s)
	skipSpace := func() {
		for i < n && isSpace(s[i]) {
			i++
		}
	}
	for {
		skipSpace()
		if i >= n {
			break
		}
		start := i
		for i < n && s[i] != '=' && !isSpace(s[i]) {
			i++
		}
		key := s[start:i]
		skipSpace()
		if key == "" || i >= n || s[i] != '=' {
			return "", false
		}
		i++ // '='
		skipSpace()
		var val strings.Builder
		if i < n && s[i] == '\'' {
			i++
			closed := false
			for i < n {
				c := s[i]
				if c == '\\' && i+1 < n {
					val.WriteByte(s[i+1])
					i += 2
					continue
				}
				if c == '\'' {
					i++
					closed = true
					break
				}
				val.WriteByte(c)
				i++
			}
			if !closed {
				return "", false
			}
		} else {
			for i < n && !isSpace(s[i]) {
				if s[i] == '\\' && i+1 < n {
					val.WriteByte(s[i+1])
					i += 2
					continue
				}
				val.WriteByte(s[i])
				i++
			}
		}
		v := val.String()
		if secretParams[strings.ToLower(key)] {
			v = maskedValue
		} else {
			v = quoteKeywordValue(v)
		}
		out = append(out, key+"="+v)
	}
	return strings.Join(out, " "), true
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}

// quoteKeywordValue quotes a value that is empty or holds whitespace, quotes
// or backslashes, escaping \ and '.
func quoteKeywordValue(v string) string {
	if v != "" && !strings.ContainsAny(v, " \t\n\r\f\v'\\") {
		return v
	}
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(v) + "'"
}
