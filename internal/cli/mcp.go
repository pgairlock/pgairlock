package cli

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/pgairlock/pgairlock/internal/mcp"
)

// localAuth accepts one bearer token (local mode) and maps it to the local principal.
type localAuth struct {
	token     string
	principal mcp.Principal
}

func (a localAuth) Authenticate(r *http.Request) (mcp.Principal, error) {
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || subtle.ConstantTimeCompare([]byte(got), []byte(a.token)) != 1 {
		return mcp.Principal{}, errors.New("invalid token")
	}
	return a.principal, nil
}

func mcpCommand(d *Deps) *cobra.Command {
	var lo labOptions
	var httpAddr, project, dir, token string
	c := &cobra.Command{
		Use:   "mcp [--http 127.0.0.1:7878]",
		Short: "Serve the propose-only MCP tools in local mode (stdio by default)",
		Long: `Serves describe_schema, lint_migration, propose_change, rehearse_change, get_proof,
list_changes, list_rules and list_attacks. There is no approve or apply tool.
Local mode stores change requests in .pgairlock/changes/ and rehearses on the local lab.
--http serves streamable HTTP on a loopback address and requires a bearer token
(--token or $` + EnvMCPToken + `).`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			lo.resolve(d)
			if project == "" {
				if wd, err := os.Getwd(); err == nil {
					project = filepath.Base(wd)
				}
			}
			principal := mcp.Principal{TokenID: "local", TokenOwner: "local:" + d.OSUser, Project: project}
			backend := &localBackend{dir: dir, lab: lo}
			ctx := cmd.Context()
			if httpAddr == "" {
				return mcp.RunStdio(ctx, backend, mcp.Config{Principal: &principal})
			}
			if token == "" {
				token = d.Getenv(EnvMCPToken)
			}
			if len(token) < 16 {
				return usagef("--http needs a bearer token of at least 16 characters (--token or $%s)", EnvMCPToken)
			}
			host, _, err := net.SplitHostPort(httpAddr)
			if err != nil {
				return usagef("--http %q: %v", httpAddr, err)
			}
			if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
				return usagef("--http %q: local mode only listens on a loopback address", httpAddr)
			}
			ln, err := net.Listen("tcp", httpAddr)
			if err != nil {
				return err
			}
			if d.OnListen != nil {
				d.OnListen(ln.Addr().String())
			}
			fmt.Fprintf(d.Stderr, "pgairlock mcp: streamable HTTP on http://%s/ (project %s)\n", ln.Addr(), project)
			srv := &http.Server{Handler: mcp.HTTPHandler(backend, localAuth{token: token, principal: principal}, nil), ReadHeaderTimeout: 10 * time.Second}
			go func() {
				<-ctx.Done()
				sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_ = srv.Shutdown(sctx)
			}()
			if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				return err
			}
			return nil
		},
	}
	lo.register(c)
	c.Flags().StringVar(&httpAddr, "http", "", "serve streamable HTTP on this loopback address instead of stdio")
	c.Flags().StringVar(&project, "project", "", "project name of the local principal (default: current directory name)")
	c.Flags().StringVar(&dir, "dir", ".pgairlock", "local state directory")
	c.Flags().StringVar(&token, "token", "", "bearer token for --http (default $"+EnvMCPToken+")")
	return c
}
