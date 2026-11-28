// Command pgairlock rehearses Postgres migrations on a clone, attacks them, and produces a Change Proof.
package main

import (
	"context"
	"os"
	"os/signal"

	"github.com/pgairlock/pgairlock/internal/cli"
)

// version is set at build time via -ldflags.
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := cli.Run(ctx, os.Args[1:], cli.Deps{Version: version})
	stop()
	os.Exit(code)
}
