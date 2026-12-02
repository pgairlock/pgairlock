// Command gallery validates the failure-gallery cases under lab/gallery
// (schema, id, sealed file inventory) without a database, and generates their
// docs. The cases are rehearsed by the integration test in this package:
//
//	go test -tags integration ./lab/cmd/gallery
//
// Subcommands (run from the repository root):
//
//	gallery                 validate every case
//	gallery pages           regenerate the site pages from the committed proofs (no database)
//	gallery regen [-case C] rehearse each reproducible case once on the lab, write
//	                        docs/gallery/<case>/{proofs,provenance.json}, then the pages
//
// See .ai/specs/2026-12-01-failure-gallery.md.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"slices"

	"github.com/pgairlock/pgairlock/internal/engineadapter"
	"github.com/pgairlock/pgairlock/lab/golden"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	cmd := ""
	if len(args) > 0 && (args[0] == "pages" || args[0] == "regen") {
		cmd, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("gallery "+cmd, flag.ExitOnError)
	root := fs.String("root", "lab/gallery", "gallery root")
	docs := fs.String("docs", "docs/gallery", "committed proofs and provenance")
	site := fs.String("site", "docs/site/src/content/docs/gallery", "generated site pages")
	only := fs.String("case", "", "regen: only this case id")
	dsn := fs.String("dsn", "", "regen: lab admin DSN (default $PGAIRLOCK_TEST_DSN, then the local lab)")
	labPort := fs.Int("lab-port", 0, "regen: allowed lab port (default $"+golden.LabPortEnv+", then 55432)")
	machine := fs.String("machine", DefaultMachine(), "regen: lab host description shown on the page")
	_ = fs.Parse(args)

	cases, err := LoadAll(*root)
	if cmd == "" {
		for _, c := range cases {
			state := "reproducible"
			if !c.Reproducible {
				state = "page only"
			}
			fmt.Printf("gallery: %s valid (%s)\n", c.ID, state)
		}
		return err
	}
	if err != nil {
		return err
	}
	if cmd == "regen" {
		if *only != "" && !slices.ContainsFunc(cases, func(c *Case) bool { return c.ID == *only }) {
			return fmt.Errorf("no gallery case %q", *only)
		}
		if *dsn == "" {
			*dsn = os.Getenv("PGAIRLOCK_TEST_DSN")
		}
		if *dsn == "" {
			*dsn = golden.DefaultDSN
		}
		ctx := context.Background()
		admin, err := golden.ConnectLab(ctx, *dsn, *labPort)
		if err != nil {
			return err
		}
		defer admin.Close(ctx)
		lc, err := golden.LoadLabConfig(golden.DefaultLabConfigPath())
		if err != nil {
			return err
		}
		o := RegenOptions{Admin: admin, Roles: engineadapter.RolesFrom(lc), DocsDir: *docs, Machine: *machine,
			Log: func(f string, a ...any) { fmt.Fprintf(os.Stderr, "gallery: "+f+"\n", a...) }}
		for _, c := range cases {
			if *only != "" && c.ID != *only {
				continue
			}
			if err := Regen(ctx, c, o); err != nil {
				return err
			}
		}
	}
	if err := WritePages(cases, *docs, *site); err != nil {
		return err
	}
	fmt.Printf("gallery: pages written to %s\n", *site)
	return nil
}
