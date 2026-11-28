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
