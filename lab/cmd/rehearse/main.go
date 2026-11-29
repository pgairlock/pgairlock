// Command rehearse is a lab development tool (not the product CLI): it
// rehearses one migration file on clones of a lab template and prints the
// Change Proof as JSON. Exit codes follow the contract: 0 green, 1 red,
// 3 amber, 5 environment error.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/pgairlock/pgairlock/internal/engineadapter"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	"github.com/pgairlock/pgairlock/pkg/engine/rehearse"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

func main() {
	dsn := flag.String("dsn", golden.DefaultDSN, "admin DSN (maintenance database postgres on 127.0.0.1/localhost, lab port only)")
	labPort := flag.Int("lab-port", 0, "allowed lab port (default $PGAIRLOCK_LAB_PORT or 55432)")
	template := flag.String("template", "pgairlock_golden", "lab template database")
	file := flag.String("file", "", "forward migration file (V…sql)")
	undo := flag.String("undo", "", "optional down migration file (U…sql)")
	cr := flag.String("cr", "CR-1", "change request id")
	queries := flag.String("queries", "lab/queries/v1", "previous-version query catalog for ATK-001")
	budget := flag.Int64("budget-ms", rehearse.DefaultBudgetMS, "read and write stall budget per table")
	hold := flag.Int("hold-ms", 0, "ATK-005a reader hold (default: catalog default)")
	seed := flag.Int64("seed", 42, "seed the template was generated with (recorded in the manifest)")
	labConfig := flag.String("lab-config", golden.DefaultLabConfigPath(), "lab config with the least-privilege role passwords (labgen -roles writes it)")
	adversarySpec := flag.String("adversary", os.Getenv(engineadapter.EnvAdversary), "let a model add attack runs, e.g. openrouter:openai/gpt-4.1-nano (off when empty)")
	authorFamily := flag.String("author-family", "", "model family of the agent that authored the migration (e.g. anthropic); the adversary must differ")
	flag.Parse()
	os.Exit(run(*dsn, *labPort, *template, *file, *undo, *cr, *queries, *budget, *hold, *seed, *labConfig, *adversarySpec, *authorFamily))
}

func run(dsn string, labPort int, template, file, undo, cr, queries string, budget int64, hold int, seed int64, labConfig, adversarySpec, authorFamily string) int {
	lc, err := golden.LoadLabConfig(labConfig)
	if err != nil {
		fmt.Fprintln(os.Stderr, "rehearse:", err)
		return 5
	}
	if file == "" {
		fmt.Fprintln(os.Stderr, "rehearse: -file is required")
		return 2
	}
	fwd, err := readFile(file)
	if err != nil {
		fmt.Fprintln(os.Stderr, "rehearse:", err)
		return 2
	}
	o := rehearse.Options{Roles: &rehearse.Roles{Rehearse: rehearse.Credential(lc.Rehearse), Probe: rehearse.Credential(lc.Probe)}, Template: template, ChangeID: cr, Forward: fwd, BudgetMS: budget, HoldMS: hold, FixtureSeed: seed}
	if undo != "" {
		u, err := readFile(undo)
		if err != nil {
			fmt.Fprintln(os.Stderr, "rehearse:", err)
			return 2
		}
		o.Undo = &u
	}
	if o.OldQueries, err = loadQueries(queries); err != nil {
		fmt.Fprintln(os.Stderr, "rehearse:", err)
		return 2
	}
	if o.Adversary, err = engineadapter.AdversaryFromSpec(adversarySpec, os.Getenv); err != nil {
		fmt.Fprintln(os.Stderr, "rehearse:", err)
		return 2
	}
	if o.Adversary != nil {
		if !engineadapter.ValidAuthorFamily(authorFamily) {
			fmt.Fprintln(os.Stderr, "rehearse: -author-family must be lowercase letters, digits or '-'")
			return 2
		}
		o.Adversary.AuthorFamily = authorFamily
	}
	ctx := context.Background()
	admin, err := golden.ConnectLab(ctx, dsn, labPort)
	if err != nil {
		fmt.Fprintln(os.Stderr, "rehearse:", err)
		return 5
	}
	defer admin.Close(ctx)
	o.Admin = admin
	res, err := rehearse.Run(ctx, o)
	if err != nil {
		fmt.Fprintln(os.Stderr, "rehearse:", err)
		return 5
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(res.Proof)
	v, reasons := proof.Evaluate(res.Proof)
	fmt.Fprintf(os.Stderr, "rehearse: verdict %s\n", v)
	for _, r := range reasons {
		fmt.Fprintln(os.Stderr, "  -", r)
	}
	switch v {
	case proof.VerdictGreen:
		return 0
	case proof.VerdictRed:
		return 1
	default:
		return 3
	}
}

func readFile(path string) (rehearse.File, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return rehearse.File{}, err
	}
	return rehearse.File{Name: filepath.Base(path), SQL: string(b)}, nil
}

// loadQueries reads <dir>/*.sql; the query id is the file name before the first '_'.
func loadQueries(dir string) ([]attack.Query, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.sql"))
	if err != nil {
		return nil, err
	}
	sort.Strings(paths)
	var out []attack.Query
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		id, _, _ := strings.Cut(filepath.Base(p), "_")
		out = append(out, attack.Query{ID: id, SQL: strings.TrimRight(strings.TrimSpace(string(b)), ";")})
	}
	return out, nil
}
