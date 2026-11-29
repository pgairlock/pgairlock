// Package api is the REST adapter (huma v2 on chi, OpenAPI 3.1 in
// api/openapi.json). It authenticates, enforces CSRF for cookie sessions,
// wraps every response in the shared envelope and delegates to internal/app,
// which authorizes each use case. There are no team, user or role routes.
package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/pgairlock/pgairlock/internal/app"
	"github.com/pgairlock/pgairlock/internal/auth"
	"github.com/pgairlock/pgairlock/internal/envelope"
	"github.com/pgairlock/pgairlock/internal/mcp"
	"github.com/pgairlock/pgairlock/internal/policy"
	"github.com/pgairlock/pgairlock/internal/store"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// Options configure the server.
type Options struct {
	// Web is the built console (web/dist): index.html, assets/, theme.js. It
	// is served at /console/* (SPA fallback) and /assets/*; nil serves a page
	// that says how to build it.
	Web fs.FS
	// InsecureCookies drops the Secure flag (plain-HTTP local development only).
	InsecureCookies bool
	// HSTS sends Strict-Transport-Security; set it only when clients reach the
	// server over TLS (directly or through a TLS-terminating proxy).
	HSTS   bool
	Logger *slog.Logger
}

// Server is the HTTP API.
type Server struct {
	app    *app.App
	opts   Options
	router chi.Router
	api    huma.API
}

const (
	CodeCSRFFailed        = "csrf_failed"
	CodeInvalidInput      = "invalid_input"
	CodeEngineUnavailable = "engine_unavailable"
	CodeConflict          = "conflict"
	CodeInternal          = "internal"
	csrfHeader            = "X-CSRF-Token"
)

// New builds the server. a may be nil to generate the OpenAPI document only.
func New(a *app.App, o Options) *Server {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	s := &Server{app: a, opts: o, router: chi.NewMux()}
	s.router.Use(s.securityHeaders, requestID, s.timing, s.authenticate)
	s.router.NotFound(s.notFound)
	s.router.MethodNotAllowed(s.notFound)

	cfg := huma.DefaultConfig("pgairlock", "0.1.0")
	cfg.CreateHooks = nil // no $schema links: responses are exactly the envelope
	cfg.SchemasPath = ""
	cfg.DocsPath = ""
	cfg.Info.Description = "Evidence from this workload on this clone. Agents propose; a DBA approves on the proof."
	cfg.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		"bearer":  {Type: "http", Scheme: "bearer"},
		"session": {Type: "apiKey", In: "cookie", Name: auth.SessionCookieName},
	}
	cfg.Security = []map[string][]string{{"bearer": {}}, {"session": {}}}
	// proof.Number is stored as its JSON literal (a Go string) and sent as an
	// unquoted JSON number: describe it as a number.
	// Every proof.Number field is a pointer (a failed probe has no value), so alias to *float64 to keep it nullable.
	cfg.Components.Schemas.RegisterTypeAlias(reflect.TypeFor[proof.Number](), reflect.TypeFor[*float64]())
	s.api = humachi.New(s.router, cfg)
	s.routes()
	s.webRoutes()
	s.mcpRoute()
	return s
}

// MCPPath serves the propose-only MCP tools (streamable HTTP, stateless).
const MCPPath = "/mcp"

// mcpRoute mounts the MCP tools behind the same authentication as REST. Only
// an agent:propose token is admitted (cookie sessions and human tokens: 401);
// the tools run the app's use cases, so authorization and audit are REST's.
func (s *Server) mcpRoute() {
	var b mcp.Backend
	if s.app != nil {
		b = s.app.MCP()
	}
	s.router.Post(MCPPath, mcp.HTTPHandler(b, mcpAuth{}, s.opts.Logger).ServeHTTP)
}

type mcpAuth struct{}

func (mcpAuth) Authenticate(r *http.Request) (mcp.Principal, error) {
	return app.MCPPrincipal(principal(r.Context()))
}

func (s *Server) Handler() http.Handler  { return s.router }
func (s *Server) OpenAPI() *huma.OpenAPI { return s.api.OpenAPI() }

type ctxKey int

const (
	keyPrincipal ctxKey = iota
	keySession
	keyStart
)

func principal(ctx context.Context) auth.Principal {
	p, _ := ctx.Value(keyPrincipal).(auth.Principal)
	return p
}

// requestID assigns a random id (128 bits, hex) to every request and echoes
// it in X-Request-Id. Unlike chi's default it carries no hostname or counter.
func requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := make([]byte, 16)
		_, _ = rand.Read(b)
		id := hex.EncodeToString(b)
		w.Header().Set("X-Request-Id", id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), middleware.RequestIDKey, id)))
	})
}

func (s *Server) timing(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), keyStart, time.Now())
		ctx = app.WithRequestID(ctx, middleware.GetReqID(ctx))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func diagnostics(ctx context.Context) envelope.Diagnostics {
	d := envelope.Diagnostics{RequestID: middleware.GetReqID(ctx)}
	if t, ok := ctx.Value(keyStart).(time.Time); ok {
		d.DurationMS = time.Since(t).Milliseconds()
	}
	return d
}

// public paths need no principal.
func public(r *http.Request) bool {
	return (r.Method == http.MethodPost && r.URL.Path == "/sessions") || strings.HasPrefix(r.URL.Path, "/openapi")
}

func unsafeMethod(m string) bool {
	return m != http.MethodGet && m != http.MethodHead && m != http.MethodOptions
}

// csrfToken is derived from the session value: only a page that can read the
// login response (same origin) knows it; the HttpOnly cookie alone is not enough.
func csrfToken(sessionValue string) string {
	sum := sha256.Sum256([]byte("pgairlock-csrf:" + sessionValue))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// authenticate resolves a bearer token or a session cookie to a principal
// (401 otherwise) and enforces CSRF on unsafe methods for cookie sessions.
func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if public(r) && s.app != nil && strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			// Logging in is not in the agent allowlist: an agent token
			// presented on a public route is still refused, scope first.
			if p, err := s.app.TokenPrincipal(r.Context(), strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")); err == nil && p.IsAgent() {
				s.denyAgent(w, r, p)
				return
			}
		}
		if public(r) || s.app == nil || isWebPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		ctx := r.Context()
		var p auth.Principal
		var err error
		if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
			p, err = s.app.TokenPrincipal(ctx, strings.TrimPrefix(h, "Bearer "))
		} else if c, cerr := r.Cookie(auth.SessionCookieName); cerr == nil {
			p, err = s.app.SessionPrincipal(ctx, c.Value)
			if err == nil && unsafeMethod(r.Method) &&
				subtle.ConstantTimeCompare([]byte(r.Header.Get(csrfHeader)), []byte(csrfToken(c.Value))) != 1 {
				writeEnvelope(w, r, http.StatusForbidden, CodeCSRFFailed, "missing or invalid "+csrfHeader+" header")
				return
			}
			ctx = context.WithValue(ctx, keySession, c.Value)
		} else {
			err = policy.Refuse(policy.CodeUnauthenticated)
		}
		if err != nil {
			var pe *policy.Error
			if errors.As(err, &pe) {
				writeEnvelope(w, r, http.StatusUnauthorized, policy.CodeUnauthenticated, "authentication required")
				return
			}
			s.opts.Logger.Error("authenticate", "err", err)
			writeEnvelope(w, r, http.StatusInternalServerError, CodeInternal, "internal error")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, keyPrincipal, p)))
	})
}

// isWebPath: the console's public static paths. Everything else is API and
// is authenticated (so an agent on an unknown path still gets scope_denied).
func isWebPath(path string) bool {
	return path == "/" || path == "/console" || strings.HasPrefix(path, "/console/") ||
		strings.HasPrefix(path, "/assets/") || path == "/theme.js" || path == "/favicon.svg"
}

// contentSecurityPolicy forbids inline scripts, eval, framing and plugins;
// the console loads only same-origin scripts, styles and API calls.
const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; " +
	"font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		if s.opts.HSTS {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}

const placeholderPage = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>pgairlock console not built</title></head>
<body><h1>pgairlock console not built</h1>
<p>The API is running. To serve the console, build it and the binary with it embedded:</p>
<pre>scripts/build-console.sh</pre>
<p>or run <code>pgairlock serve --web-dir web/dist</code> after <code>pnpm --dir web build</code>.</p>
<p>API description: <a href="/openapi.json">/openapi.json</a></p>
</body></html>
`

// webRoutes serves the console: / → /console/, /console/* → index.html (SPA
// routes), static files (assets/, theme.js) as they are, 404 if missing.
func (s *Server) webRoutes() {
	s.router.Get("/", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/console/", http.StatusFound)
	})
	index := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if s.opts.Web == nil {
			_, _ = w.Write([]byte(placeholderPage))
			return
		}
		b, err := fs.ReadFile(s.opts.Web, "index.html")
		if err != nil {
			_, _ = w.Write([]byte(placeholderPage))
			return
		}
		_, _ = w.Write(b)
	}
	s.router.Get("/console", index)
	s.router.Get("/console/*", index)
	if s.opts.Web == nil {
		return
	}
	files := http.FileServerFS(s.opts.Web)
	s.router.Get("/assets/*", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable") // content-hashed names
		files.ServeHTTP(w, r)
	})
	for _, f := range []string{"/theme.js", "/favicon.svg"} {
		s.router.Get(f, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-cache")
			files.ServeHTTP(w, r)
		})
	}
}

// notFound: no such route. Agents get scope_denied (the scope check covers
// routes that do not exist for humans); humans get not_found.
func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	if p := principal(r.Context()); p.IsAgent() {
		s.denyAgent(w, r, p)
		return
	}
	writeEnvelope(w, r, http.StatusNotFound, policy.CodeNotFound, notFoundMessage)
}

const agentScopeMessage = "agent tokens may only propose, lint, rehearse, attack and read"

// denyAgent answers 403 scope_denied to an agent token outside its allowlist
// and audits the attempt (authz spec: every 403 writes an audit entry).
func (s *Server) denyAgent(w http.ResponseWriter, r *http.Request, p auth.Principal) {
	if err := s.app.DenyAgentRoute(r.Context(), p, r.Method, r.URL.Path); err != nil {
		var pe *policy.Error
		if !errors.As(err, &pe) {
			s.opts.Logger.Error("audit agent scope denial", "err", err)
			writeEnvelope(w, r, http.StatusInternalServerError, CodeInternal, "internal error")
			return
		}
	}
	writeEnvelope(w, r, http.StatusForbidden, policy.CodeScopeDenied, agentScopeMessage)
}

const notFoundMessage = "not found"

func writeEnvelope(w http.ResponseWriter, r *http.Request, status int, code, msg string) {
	e := envelope.Fail(code, msg)
	e.Diagnostics = diagnostics(r.Context())
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(e)
}

// apiError is a StatusError whose body is the envelope.
type apiError struct {
	status int
	env    envelope.Envelope
}

func (e *apiError) Error() string                { return e.env.Error.Code + ": " + e.env.Error.Message }
func (e *apiError) GetStatus() int               { return e.status }
func (e *apiError) MarshalJSON() ([]byte, error) { return json.Marshal(e.env) }

func newAPIError(ctx context.Context, status int, code, msg string) *apiError {
	e := envelope.Fail(code, msg)
	e.Diagnostics = diagnostics(ctx)
	switch code {
	case policy.CodeProofNotGreen, policy.CodeProofStale, policy.CodeProofChanged:
		e.Recovery = []string{"rehearse the change again and review the new proof"}
	case policy.CodeReasonRequired:
		e.Recovery = []string{"give a reason (at least 20 characters for an exception)"}
	case policy.CodeRunConcurrencyLimit:
		e.NextAction = "wait for this token's running rehearsal to finish, then rehearse again"
	case policy.CodeRunHourlyLimit:
		e.NextAction = "wait until the token's oldest rehearsal of the last hour is an hour old, then rehearse again"
	}
	return &apiError{status: status, env: e}
}

func init() {
	// Huma's own errors (validation, unknown errors) use the envelope too.
	huma.NewErrorWithContext = func(hctx huma.Context, status int, msg string, errs ...error) huma.StatusError {
		var ctx context.Context = context.Background()
		if hctx != nil {
			ctx = hctx.Context()
		}
		code := CodeInternal
		switch {
		case status == http.StatusNotFound:
			code, msg = policy.CodeNotFound, notFoundMessage
		case status >= 400 && status < 500:
			code = CodeInvalidInput
		}
		parts := []string{msg}
		for _, e := range errs {
			if e != nil && status < 500 {
				parts = append(parts, e.Error())
			}
		}
		out := newAPIError(ctx, status, code, strings.Join(parts, "; "))
		if status == http.StatusUnprocessableEntity {
			for _, err := range errs {
				var detail *huma.ErrorDetail
				if errors.As(err, &detail) && strings.HasPrefix(detail.Location, "body.") {
					if out.env.Error.Fields == nil {
						out.env.Error.Fields = map[string]string{}
					}
					out.env.Error.Fields[strings.TrimPrefix(detail.Location, "body.")] = detail.Message
				}
			}
		}
		return out
	}
}

// fail converts a use-case error to an envelope error.
func (s *Server) fail(ctx context.Context, err error) error {
	var pe *policy.Error
	var ie *app.InputError
	var pg *pgconn.PgError
	switch {
	case errors.As(err, &pe):
		msg := strings.ReplaceAll(pe.Code, "_", " ")
		if pe.Code == policy.CodeNotFound {
			msg = notFoundMessage
		}
		return newAPIError(ctx, pe.HTTP, pe.Code, msg)
	case errors.As(err, &ie):
		out := newAPIError(ctx, http.StatusUnprocessableEntity, CodeInvalidInput, ie.Msg)
		out.env.Error.Fields = ie.Fields
		return out
	case errors.Is(err, app.ErrEngineUnavailable):
		return newAPIError(ctx, http.StatusServiceUnavailable, CodeEngineUnavailable, err.Error())
	case errors.Is(err, store.ErrNotFound):
		return newAPIError(ctx, http.StatusNotFound, policy.CodeNotFound, notFoundMessage)
	case errors.As(err, &pg) && pg.Code == "23505":
		return newAPIError(ctx, http.StatusConflict, CodeConflict, "already exists")
	}
	s.opts.Logger.Error("request failed", "request_id", middleware.GetReqID(ctx), "err", err)
	return newAPIError(ctx, http.StatusInternalServerError, CodeInternal, "internal error")
}

// Env is the typed response envelope (same JSON as internal/envelope).
type Env[T any] struct {
	OK          bool                 `json:"ok"`
	Data        T                    `json:"data"`
	Error       *envelope.Error      `json:"error"`
	NextAction  string               `json:"next_action,omitempty"`
	Recovery    []string             `json:"recovery"`
	Hints       []string             `json:"hints"`
	Diagnostics envelope.Diagnostics `json:"diagnostics"`
}

// Resp is a huma output carrying an envelope body.
type Resp[T any] struct {
	Body Env[T]
}

func ok[T any](ctx context.Context, data T, next string) *Resp[T] {
	return &Resp[T]{Body: Env[T]{OK: true, Data: data, NextAction: next, Recovery: []string{}, Hints: []string{}, Diagnostics: diagnostics(ctx)}}
}
