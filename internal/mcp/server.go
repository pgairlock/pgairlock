package mcp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pgairlock/pgairlock/internal/envelope"
)

// Version is reported to MCP clients.
var Version = "dev"

// Instructions are sent to every client at initialization.
const Instructions = `pgairlock MCP server (propose-only).

Workflow for a schema change:
1. describe_schema: read the project's schema (DDL only, never row data).
2. lint_migration: lint each migration file; fix findings (each has a rule id, line and safe alternative).
3. propose_change: submit the forward (V) file and, if possible, an undo (U) file. Mark files that must run outside a transaction (CREATE INDEX CONCURRENTLY) with the first line "-- pgairlock:no-transaction". Migrations kept in a tool's layout (Flyway, Prisma Migrate, Drizzle Kit) are sent as {tool, files} with files as path → content; they are rehearsed the way that tool runs them.
4. rehearse_change: run the change on a clone of the lab template under a synthetic workload and attacks.
5. get_proof: read the Change Proof. Red or amber: read the reasons, change the migration, propose again and rehearse again.

Agents cannot approve or apply changes, and cannot manage tokens, roles or budgets. A DBA decides in the console on a green proof.
Every result is an envelope {ok, data, error, next_action, recovery, hints, diagnostics}; follow next_action and recovery.
The proof is "evidence from this workload on this clone", not a guarantee for production.`

// Config configures one server instance.
type Config struct {
	// Principal the session acts for. Without a valid principal every tool refuses.
	Principal *Principal
	Logger    *slog.Logger
}

// New builds the propose-only MCP server. Tools are registered by the tool_*.go files.
func New(b Backend, cfg Config) *sdk.Server {
	s := sdk.NewServer(&sdk.Implementation{Name: "pgairlock", Version: Version}, &sdk.ServerOptions{
		Instructions: Instructions,
		Logger:       cfg.Logger,
	})
	t := &tools{backend: b, principal: cfg.Principal}
	for _, register := range registry {
		register(s, t)
	}
	return s
}

// registry lists the tool registration functions. Each tool_*.go file adds itself in init().
var registry []func(*sdk.Server, *tools)

type tools struct {
	backend   Backend
	principal *Principal
}

// RunStdio serves one session over stdin/stdout.
func RunStdio(ctx context.Context, b Backend, cfg Config) error {
	return New(b, cfg).Run(ctx, &sdk.StdioTransport{})
}

// Authenticator resolves the principal of an HTTP request (bearer agent token).
// It must refuse tokens without the agent:propose scope.
type Authenticator interface {
	Authenticate(r *http.Request) (Principal, error)
}

type principalKey struct{}

// HTTPHandler serves streamable HTTP in stateless mode: every request is
// authenticated and gets a server bound to that request's principal, so a
// session cannot outlive or change its token.
func HTTPHandler(b Backend, authn Authenticator, logger *slog.Logger) http.Handler {
	h := sdk.NewStreamableHTTPHandler(func(r *http.Request) *sdk.Server {
		p, _ := r.Context().Value(principalKey{}).(Principal)
		return New(b, Config{Principal: &p, Logger: logger})
	}, &sdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true, Logger: logger})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, err := authn.Authenticate(r)
		if err != nil || !p.Valid() {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("WWW-Authenticate", `Bearer realm="pgairlock"`)
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
			return
		}
		h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, p)))
	})
}

var changeIDPattern = regexp.MustCompile(`^CR-[1-9][0-9]*$`)

// Maximum migration file size accepted from an agent.
const maxSQLBytes = 256 << 10

func requestID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "mcp-" + hex.EncodeToString(b[:])
}

// call runs fn with the session principal and wraps the outcome in the shared envelope.
func (t *tools) call(start time.Time, fn func(p Principal) envelope.Envelope) (*sdk.CallToolResult, any, error) {
	var env envelope.Envelope
	if !t.principal.Valid() {
		env = envelope.Fail(envelope.CodeUnauthorized, "This MCP session has no principal (agent token owner and project).")
		env.NextAction = "Configure an agent:propose token for one project (pgairlock.yaml for stdio, bearer token for HTTP) and reconnect."
	} else {
		env = fn(*t.principal)
	}
	env.Diagnostics = envelope.Diagnostics{RequestID: requestID(), DurationMS: time.Since(start).Milliseconds()}
	return &sdk.CallToolResult{IsError: !env.OK}, env, nil
}

// fail converts a backend error into an envelope. Unknown errors never pass their text through.
func fail(err error) envelope.Envelope {
	var be *Error
	if errors.As(err, &be) {
		env := envelope.Fail(be.Code, be.Message)
		env.Recovery, env.NextAction = be.Recovery, be.NextAction
		return env
	}
	env := envelope.Fail(envelope.CodeEnvironment, "The server could not complete the request.")
	env.NextAction = "Retry later; if it persists, report the request_id to an operator."
	return env
}

func invalid(msg, next string) envelope.Envelope {
	env := envelope.Fail(envelope.CodeInvalidInput, msg)
	env.NextAction = next
	return env
}
