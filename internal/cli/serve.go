package cli

import (
	"context"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/pgairlock/pgairlock/internal/api"
	"github.com/pgairlock/pgairlock/internal/app"
	"github.com/pgairlock/pgairlock/internal/store"
	"github.com/pgairlock/pgairlock/internal/webdist"
)

// EnvSecretKey holds the base64 32-byte key that seals connection DSNs.
const EnvSecretKey = "PGAIRLOCK_SECRET_KEY"

func serveCommand(d *Deps) *cobra.Command {
	var addr, dsn, webDir string
	var migrate, insecureCookies bool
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
			opts := api.Options{InsecureCookies: insecureCookies}
			if webDir != "" {
				opts.Web = os.DirFS(webDir)
			} else if embedded := webdist.FS(); embedded != nil {
				opts.Web = embedded // release builds (-tags webdist)
			}
			// The engine adapter comes from the engine track; until then rehearsals answer 503.
			srv := &http.Server{Handler: api.New(app.New(st, app.UnavailableEngine{}), opts).Handler(),
				ReadHeaderTimeout: 10 * time.Second}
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
	cmd.Flags().StringVar(&webDir, "web-dir", "", "serve the console's static files (web/dist) from this directory")
	cmd.Flags().BoolVar(&migrate, "migrate", true, "apply state migrations on start")
	cmd.Flags().BoolVar(&insecureCookies, "insecure-cookies", false, "drop the Secure cookie flag (plain-HTTP local development only)")
	return cmd
}
