//go:build integration

package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pgairlock/pgairlock/internal/store/storetest"
)

func TestServe_MigratesAndServes(t *testing.T) {
	dsn := storetest.NewDatabase(t)
	web := t.TempDir()
	if err := os.WriteFile(filepath.Join(web, "index.html"), []byte("<title>console</title>"), 0o644); err != nil {
		t.Fatal(err)
	}
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{3}, 32))
	ctx, cancel := context.WithCancel(context.Background())
	addr := make(chan string, 1)
	done := make(chan int, 1)
	var errb bytes.Buffer
	go func() {
		done <- Run(ctx, []string{"serve", "--addr", "127.0.0.1:0", "--database-url", dsn, "--web-dir", web}, Deps{
			Stdout: io.Discard, Stderr: &errb, OSUser: "op",
			Getenv: func(k string) string {
				if k == EnvSecretKey {
					return key
				}
				return ""
			},
			OnListen: func(a string) { addr <- a },
		})
	}()
	var base string
	select {
	case a := <-addr:
		base = "http://" + a
	case code := <-done:
		t.Fatalf("serve exited %d: %s", code, errb.String())
	case <-time.After(20 * time.Second):
		t.Fatal("serve did not start")
	}
	get := func(path string) (int, string) {
		r, err := http.Get(base + path)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return r.StatusCode, string(b)
	}
	if code, body := get("/openapi.json"); code != 200 || !strings.Contains(body, `"openapi":"3.1`) && !strings.Contains(body, `"openapi": "3.1`) {
		t.Fatalf("openapi: %d", code)
	}
	if code, body := get("/me"); code != 401 || !strings.Contains(body, "unauthenticated") {
		t.Fatalf("me without session: %d %s", code, body)
	}
	if code, body := get("/"); code != 200 || !strings.Contains(body, "console") {
		t.Fatalf("web: %d %s", code, body)
	}
	// Same origin: the console route and the API answer from this server, with the security headers.
	for _, path := range []string{"/console/changes/CR-1", "/openapi.json"} {
		r, err := http.Get(base + path)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != 200 || r.Header.Get("X-Frame-Options") != "DENY" ||
			!strings.Contains(r.Header.Get("Content-Security-Policy"), "script-src 'self'") || r.Header.Get("Strict-Transport-Security") != "" {
			t.Errorf("%s: %d headers %v", path, r.StatusCode, r.Header)
		}
	}
	cancel()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("serve exit %d: %s", code, errb.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not stop")
	}
}

func TestServe_RequiresSecretKey(t *testing.T) {
	dsn := storetest.NewDatabase(t)
	code := Run(context.Background(), []string{"serve", "--database-url", dsn}, Deps{Stdout: io.Discard, Stderr: io.Discard,
		Getenv: func(string) string { return "" }})
	if code != 2 {
		t.Fatalf("exit %d, want 2", code)
	}
}
