package cli

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/pgairlock/pgairlock/internal/api"
	"github.com/pgairlock/pgairlock/internal/app"
	"github.com/pgairlock/pgairlock/internal/engineadapter"
	"github.com/pgairlock/pgairlock/internal/store"
	"github.com/pgairlock/pgairlock/pkg/engine/clone"
	"github.com/pgairlock/pgairlock/web"
)

// EnvSecretKey holds the base64 32-byte key that seals connection DSNs.
const EnvSecretKey = "PGAIRLOCK_SECRET_KEY"

// serveEngine returns the real engine when a lab is configured
// (PGAIRLOCK_LAB_DSN, PGAIRLOCK_LAB_TEMPLATE, PGAIRLOCK_LAB_QUERIES, optional
// PGAIRLOCK_WORKLOAD), else an
// engine that refuses every rehearsal, so the console never shows an unmeasured proof.
func serveEngine(getenv func(string) string) (app.Engine, error) {
	e, err := engineadapter.FromEnv(getenv)
	if err != nil {
		return app.UnavailableEngine{}, err
	}
	if e == nil {
		if getenv(engineadapter.EnvAdversary) != "" {
			return app.UnavailableEngine{}, usagef("--adversary / %s needs a lab (%s)", engineadapter.EnvAdversary, engineadapter.EnvLabDSN)
		}
		return app.UnavailableEngine{}, nil
	}
	return e, nil
}

// withAdversaryFlag lets serve --adversary override PGAIRLOCK_ADVERSARY.
func withAdversaryFlag(getenv func(string) string, flag string) func(string) string {
	if flag == "" {
		return getenv
	}
	return func(k string) string {
		if k == engineadapter.EnvAdversary {
			return flag
		}
		return getenv(k)
	}
}

// startupSweepTimeout bounds the startup sweep, so a lab that accepts
// connections and then hangs cannot keep serve from listening (a variable for tests).
var startupSweepTimeout = 15 * time.Second

// sweepClones runs the engine's startup sweep before serve takes requests:
// clones a crashed run recorded in the lease table are dropped. A failed
// sweep does not stop the server (the console works without a lab, and every
// rehearsal's own lease takeover drops the same records); it is reported.
// serve waits at most startupSweepTimeout: the sweep's context ends then, and
// a sweep still running (a statement that ignores the cancel) is left to
// finish in the background while serve starts.
func sweepClones(ctx context.Context, d *Deps, eng app.Engine) {
	s, ok := eng.(interface{ SweepClones(context.Context) error })
	if !ok {
		return
	}
	sctx, cancel := context.WithTimeout(ctx, startupSweepTimeout)
	defer cancel()
	errc := make(chan error, 1)
	go func() { errc <- s.SweepClones(sctx) }()
	var err error
	select {
	case err = <-errc:
	case <-sctx.Done():
		err = fmt.Errorf("no answer from the lab within %v: %w", startupSweepTimeout, sctx.Err())
	}
	switch {
	case errors.Is(err, clone.ErrLeaseTimeout):
		fmt.Fprintln(d.Stderr, "serve: startup clone sweep skipped: another run holds the lab lease (its successor sweeps)")
	case err != nil:
		fmt.Fprintf(d.Stderr, "serve: startup clone sweep failed: %v\n", err)
	}
}

func serveCommand(d *Deps) *cobra.Command {
	var addr, dsn, webDir, adversarySpec string
	var migrate, insecureCookies, hsts bool
	cmd := &cobra.Command{Use: "serve", Short: "Run the REST API and console", Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			ctx := c.Context()
			if dsn == "" {
				dsn = d.Getenv(EnvDatabaseURL)
			}
			if dsn == "" {
				return usagef("no state database: pass --database-url or set %s", EnvDatabaseURL)
			}
			key, err := base64.StdEncoding.DecodeString(d.Getenv(EnvSecretKey))
			if err != nil || len(key) != 32 {
				return usagef("%s must be a base64-encoded 32-byte key", EnvSecretKey)
			}
			sealer, err := store.NewAESSealer(key)
			if err != nil {
				return err
			}
			if migrate {
				if err := store.Migrate(ctx, dsn); err != nil {
					return err
				}
			}
			st, err := store.Open(ctx, dsn, store.Options{Sealer: sealer})
			if err != nil {
				return err
			}
			defer st.Close()
			// The console is embedded when built with -tags webdist (scripts/build-console.sh).
			opts := api.Options{InsecureCookies: insecureCookies, HSTS: hsts, Web: web.Dist()}
			if webDir != "" {
				opts.Web = os.DirFS(webDir)
			}
			eng, err := serveEngine(withAdversaryFlag(d.Getenv, adversarySpec))
			if err != nil {
				return err
			}
			sweepClones(ctx, d, eng)
			a := app.New(st, eng)
			// P-AC26: before serving, stale the changes an engine upgrade invalidated.
			if _, _, err := a.SweepEngineUpgrade(ctx); err != nil {
				return err
			}
			srv := &http.Server{Handler: api.New(a, opts).Handler(), ReadHeaderTimeout: 10 * time.Second}
			ln, err := net.Listen("tcp", addr)
			if err != nil {
				return err
			}
			if d.OnListen != nil {
				d.OnListen(ln.Addr().String())
			}
			errc := make(chan error, 1)
			go func() { errc <- srv.Serve(ln) }()
			select {
			case err := <-errc:
				return err
			case <-ctx.Done():
				shut, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				if err := srv.Shutdown(shut); err != nil {
					return err
				}
				if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
					return err
				}
				return nil
			}
		}}
	cmd.Flags().StringVar(&addr, "addr", "127.0.0.1:8080", "listen address")
	cmd.Flags().StringVar(&dsn, "database-url", "", "state database DSN (default $"+EnvDatabaseURL+")")
	cmd.Flags().StringVar(&webDir, "web-dir", "", "serve the console from this directory (web/dist) instead of the embedded build")
	cmd.Flags().BoolVar(&migrate, "migrate", true, "apply state migrations on start")
	cmd.Flags().BoolVar(&insecureCookies, "insecure-cookies", false, "drop the Secure cookie flag (plain-HTTP local development only)")
	cmd.Flags().BoolVar(&hsts, "hsts", false, "send Strict-Transport-Security (only when clients reach the server over TLS)")
	cmd.Flags().StringVar(&adversarySpec, "adversary", "", "let a model add attack runs, e.g. openrouter:openai/gpt-4.1-nano (default $PGAIRLOCK_ADVERSARY; off when empty)")
	return cmd
}
