package store

import (
	"bytes"
	"strings"
	"testing"
)

func TestMaskDSN(t *testing.T) {
	for in, want := range map[string]string{
		"postgres://app:s3cret@db:5432/x?sslmode=disable": "postgres://app:***@db:5432/x?sslmode=disable",
		"postgres://app@db/x":                             "postgres://app@db/x",
		"host=db user=app password=s3cret dbname=x":       "host=db user=app password=*** dbname=x",
		"host=db password='a b c' dbname=x":               "host=db password=*** dbname=x",
	} {
		if got := MaskDSN(in); got != want {
			t.Errorf("MaskDSN(%q) = %q, want %q", in, got, want)
		}
	}
}

// The DSN is parsed as libpq does (pgconn), not matched with a pattern: quoted
// values with escaped quotes and spaces, URL-encoded passwords, passwords in
// the query string and other secret parameters never leak.
func TestMaskDSN_ParsedLikeLibpq(t *testing.T) {
	for _, tc := range []struct {
		in, secret string
		want       []string // substrings the masked form keeps
	}{
		{`host=db user=app password='it\'s a pass' dbname=x`, "a pass", []string{"host=db", "user=app", "password=***", "dbname=x"}},
		{`host=db password='a\\b c' user=app`, `a\\b`, []string{"password=***", "user=app"}},
		{`password=xyz host=db`, "xyz", []string{"password=***", "host=db"}},
		{`host=db user=app password = spaced-secret dbname=x`, "spaced-secret", []string{"password=***", "dbname=x"}},
		{"postgres://app:p%40ss%3Aw0rd@db:5432/x?sslmode=require", "p%40ss", []string{"postgres://app:***@db:5432/x", "sslmode=require"}},
		{"postgres://app:p%40ss%3Aw0rd@db:5432/x", "w0rd", []string{"***"}},
		{"postgres://db/x?user=app&password=qsecret", "qsecret", []string{"user=app"}},
		{"postgres://app@db/x?sslpassword=keypass", "keypass", []string{"app@db"}},
		{`host=db sslpassword=keypass2 user=app`, "keypass2", []string{"user=app"}},
	} {
		got := MaskDSN(tc.in)
		if strings.Contains(got, tc.secret) {
			t.Errorf("MaskDSN(%q) = %q leaks %q", tc.in, got, tc.secret)
		}
		for _, w := range tc.want {
			if !strings.Contains(got, w) {
				t.Errorf("MaskDSN(%q) = %q, want it to contain %q", tc.in, got, w)
			}
		}
	}
	// An unparseable DSN is never echoed back.
	if got := MaskDSN("host='unterminated password=s3cret"); strings.Contains(got, "s3cret") || strings.Contains(got, "unterminated") {
		t.Errorf("unparseable DSN echoed: %q", got)
	}
}

func TestAESSealerRoundTrip(t *testing.T) {
	s, err := NewAESSealer(bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := s.Seal([]byte("postgres://app:s3cret@db/x"))
	if err != nil || strings.Contains(string(sealed), "s3cret") {
		t.Fatalf("seal: %v", err)
	}
	plain, err := s.Open(sealed)
	if err != nil || string(plain) != "postgres://app:s3cret@db/x" {
		t.Fatalf("open: %q %v", plain, err)
	}
	sealed[len(sealed)-1] ^= 1
	if _, err := s.Open(sealed); err == nil {
		t.Fatal("tampered ciphertext opened")
	}
	if _, err := NewAESSealer([]byte("short")); err == nil {
		t.Fatal("short key accepted")
	}
}
