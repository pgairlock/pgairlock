package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/fstest"
)

var consoleFS = fstest.MapFS{
	"index.html":     {Data: []byte(`<!doctype html><title>pgairlock console</title><script type="module" src="/assets/app.js"></script>`)},
	"assets/app.js":  {Data: []byte(`console.log("app")`)},
	"assets/app.css": {Data: []byte(`body{}`)},
	"theme.js":       {Data: []byte(`// theme`)},
}

func get(t *testing.T, h http.Handler, path string) *http.Response {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec.Result()
}

func body(t *testing.T, r *http.Response) string {
	t.Helper()
	b, _ := io.ReadAll(r.Body)
	return string(b)
}

func TestWeb_ConsoleSPAAndAssets(t *testing.T) {
	h := New(nil, Options{Web: consoleFS}).Handler()

	if r := get(t, h, "/"); r.StatusCode != http.StatusFound || r.Header.Get("Location") != "/console/" {
		t.Fatalf("/ → %d %q, want redirect to /console/", r.StatusCode, r.Header.Get("Location"))
	}
	for _, path := range []string{"/console/", "/console/changes", "/console/changes/CR-7", "/console/login"} {
		r := get(t, h, path)
		if r.StatusCode != 200 || !strings.Contains(body(t, r), "pgairlock console") || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/html") {
			t.Errorf("%s: %d, want the console index (SPA fallback)", path, r.StatusCode)
		}
		if cc := r.Header.Get("Cache-Control"); cc != "no-cache" {
			t.Errorf("%s: Cache-Control %q, index must not be cached", path, cc)
		}
	}
	if r := get(t, h, "/assets/app.js"); r.StatusCode != 200 || body(t, r) != `console.log("app")` {
		t.Fatalf("asset: %d", r.StatusCode)
	}
	if r := get(t, h, "/assets/missing.js"); r.StatusCode != 404 {
		t.Fatalf("missing asset: %d, want 404 (no SPA fallback for assets)", r.StatusCode)
	}
}

func TestWeb_SecurityHeaders(t *testing.T) {
	h := New(nil, Options{Web: consoleFS}).Handler()
	for _, path := range []string{"/console/", "/assets/app.js", "/openapi.json", "/me"} {
		r := get(t, h, path)
		csp := r.Header.Get("Content-Security-Policy")
		for _, want := range []string{"default-src 'self'", "script-src 'self'", "frame-ancestors 'none'", "object-src 'none'", "base-uri 'none'"} {
			if !strings.Contains(csp, want) {
				t.Errorf("%s: CSP %q lacks %q", path, csp, want)
			}
		}
		if strings.Contains(csp, "unsafe-inline") || strings.Contains(csp, "unsafe-eval") {
			t.Errorf("%s: CSP allows inline or eval: %q", path, csp)
		}
		for k, v := range map[string]string{"X-Frame-Options": "DENY", "Referrer-Policy": "no-referrer", "X-Content-Type-Options": "nosniff"} {
			if got := r.Header.Get(k); got != v {
				t.Errorf("%s: %s = %q, want %q", path, k, got, v)
			}
		}
		if r.Header.Get("Strict-Transport-Security") != "" {
			t.Errorf("%s: HSTS sent without the TLS flag", path)
		}
	}
	hsts := New(nil, Options{Web: consoleFS, HSTS: true}).Handler()
	if v := get(t, hsts, "/console/").Header.Get("Strict-Transport-Security"); !strings.HasPrefix(v, "max-age=") {
		t.Fatalf("HSTS with the TLS flag: %q", v)
	}
}

// Request ids are random and reveal nothing about the host (chi's default prefixes the hostname).
func TestRequestID_RandomNoHostname(t *testing.T) {
	h := New(nil, Options{}).Handler()
	host, _ := os.Hostname()
	a := get(t, h, "/openapi.json").Header.Get("X-Request-Id")
	b := get(t, h, "/openapi.json").Header.Get("X-Request-Id")
	if len(a) != 32 || a == b || (host != "" && strings.Contains(a, host)) {
		t.Fatalf("request ids %q %q", a, b)
	}
}

func TestWeb_PlaceholderWithoutBuild(t *testing.T) {
	h := New(nil, Options{}).Handler()
	r := get(t, h, "/console/")
	if r.StatusCode != 200 || !strings.Contains(body(t, r), "scripts/build-console.sh") {
		t.Fatalf("placeholder: %d", r.StatusCode)
	}
	if r.Header.Get("Content-Security-Policy") == "" {
		t.Fatal("placeholder without security headers")
	}
}
