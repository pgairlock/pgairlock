package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	oexec "os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/internal/engineadapter"
	"github.com/pgairlock/pgairlock/pkg/engine/rehearse"
	"github.com/pgairlock/pgairlock/pkg/proof/render"
)

// RegenOptions configures Regen.
type RegenOptions struct {
	Admin   *pgx.Conn // lab maintenance database, lab admin
	Roles   *rehearse.Roles
	DocsDir string // docs/gallery
	Machine string // human description of the lab host, recorded and shown on the page
	Log     func(format string, a ...any)
}

// Regen rehearses each variant of a reproducible case once on its lab
// template, refuses proofs that do not meet the case's expectations, and
// writes docs/gallery/<case>/proofs/{incident,fixed}.{json,md} and
// provenance.json. Pages are generated from these files by WritePages.
func Regen(ctx context.Context, c *Case, o RegenOptions) error {
	if !c.Reproducible {
		return nil
	}
	tr, err := EnsureTemplate(ctx, o.Admin, c)
	if err != nil {
		return err
	}
	o.Log("%s: template %s (%d rows) built=%v in %v", c.ID, c.Template.Name, c.Template.Rows, tr.Built, tr.Duration.Round(time.Millisecond))
	var server string
	if err := o.Admin.QueryRow(ctx, "SHOW server_version").Scan(&server); err != nil {
		return err
	}
	hashes, err := caseFileHashes(c)
	if err != nil {
		return err
	}
	pv := Provenance{Schema: ProvenanceSchema, Case: c.ID, Commit: gitCommit(), Generated: time.Now().UTC().Format(time.DateOnly),
		RecipeSHA256: tr.Hash, Template: *c.Template, BudgetMS: c.BudgetMS, Files: hashes,
		Tool:     ToolInfo{EngineVersion: rehearse.EngineVersion, GoVersion: runtime.Version()},
		Lab:      LabInfo{Machine: o.Machine, ServerVersion: strings.Fields(server + " ")[0]},
		Variants: map[string]VariantProvenance{}}
	out := map[string][]byte{}
	for _, name := range variants {
		v := c.variant(name)
		run := Run{Case: c.ID, Variant: name, N: 1, Template: c.Template.Name, BudgetMS: c.BudgetMS}
		if run.Forward, err = readFile(c.Dir, v.File); err != nil {
			return err
		}
		if v.Undo != nil {
			u, err := readFile(c.Dir, *v.Undo)
			if err != nil {
				return err
			}
			run.Undo = &u
		}
		if v.Queries != nil {
			if run.Queries, err = engineadapter.LoadQueries(filepath.Join(c.Dir, "queries")); err != nil {
				return err
			}
		}
		res, err := rehearse.Run(ctx, rehearse.Options{Admin: o.Admin, Roles: o.Roles, Template: run.Template, BudgetMS: run.BudgetMS,
			Forward: run.Forward, Undo: run.Undo, OldQueries: run.Queries})
		if err != nil {
			return fmt.Errorf("%s %s: %w", c.ID, name, err)
		}
		p := res.Proof
		o.Log("%s %s: verdict %s", c.ID, name, p.Verdict)
		if errs := checkProof(c, v.Expect, p); len(errs) > 0 {
			return fmt.Errorf("%s %s: the proof does not meet the case's expectations, nothing written: %w", c.ID, name, errors.Join(errs...))
		}
		b, err := json.MarshalIndent(p, "", "  ")
		if err != nil {
			return err
		}
		out[proofPath(name, "json")] = append(b, '\n')
		out[proofPath(name, "md")] = []byte(render.Markdown(p))
		pv.Variants[name] = VariantProvenance{Proof: proofPath(name, "json"), ProofDigest: p.ProofDigest, Manifest: res.Manifest}
	}
	b, err := json.MarshalIndent(pv, "", "  ")
	if err != nil {
		return err
	}
	out["provenance.json"] = append(b, '\n')
	dir := filepath.Join(o.DocsDir, c.ID)
	for name, body := range out {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, body, 0o644); err != nil {
			return err
		}
	}
	// Check what was written the way the provenance test will.
	d, err := LoadDocs(dir)
	if err != nil {
		return err
	}
	if errs := VerifyProvenance(c, d); len(errs) > 0 {
		return fmt.Errorf("%s: written proofs fail provenance: %w", c.ID, errors.Join(errs...))
	}
	return nil
}

// WritePages writes every case page and the index into siteDir from the
// committed case files, proofs and provenance (no database).
func WritePages(cases []*Case, docsDir, siteDir string) error {
	docs := map[string]*Docs{}
	pages := map[string]string{}
	for _, c := range cases {
		if c.Reproducible {
			d, err := LoadDocs(filepath.Join(docsDir, c.ID))
			if err != nil {
				return fmt.Errorf("case %s: %w (run regen for it on the lab)", c.ID, err)
			}
			docs[c.ID] = d
		}
		page, err := RenderPage(c, docs[c.ID])
		if err != nil {
			return err
		}
		pages[c.ID+".md"] = page
	}
	pages["index.md"] = RenderIndex(cases, docs)
	if err := os.MkdirAll(siteDir, 0o755); err != nil {
		return err
	}
	for name, body := range pages {
		if err := os.WriteFile(filepath.Join(siteDir, name), []byte(body), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func gitCommit() string {
	b, err := oexec.Command("git", "rev-parse", "HEAD").Output()
	if err != nil {
		return "unknown"
	}
	return strings.TrimSpace(string(b))
}

// DefaultMachine describes the host: the CPU brand where the OS reports it, and GOOS/GOARCH.
func DefaultMachine() string {
	m := runtime.GOOS + "/" + runtime.GOARCH
	if runtime.GOOS == "darwin" {
		if b, err := oexec.Command("sysctl", "-n", "machdep.cpu.brand_string").Output(); err == nil && len(strings.TrimSpace(string(b))) > 0 {
			return strings.TrimSpace(string(b)) + " (" + m + ")"
		}
	}
	return m
}
