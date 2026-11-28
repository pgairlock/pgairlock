// Command pgairlock rehearses Postgres migrations on a clone, attacks them, and produces a Change Proof.
package main

import (
	"fmt"
	"os"
)

// version is set at build time via -ldflags.
var version = "dev"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Println("pgairlock", version)
		return
	}
	fmt.Fprintln(os.Stderr, "usage: pgairlock <command> (see `pgairlock version`)")
	os.Exit(2)
}
