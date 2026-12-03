// Package migsource is the one implementation of "read a migration tool's
// layout" shared by the CLI (--from/--dir), REST, MCP and the Action
// (migration sources spec, M-AC10): the adapter registry, the validation of a
// source's settings and of its file paths, loading files sent as path →
// content through a temporary directory, and the v2 description (source,
// segments, script_sha) of the result.
package migsource

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/pgairlock/pgairlock/pkg/engine/rehearse"
	"github.com/pgairlock/pgairlock/pkg/engine/source"
	"github.com/pgairlock/pgairlock/pkg/engine/source/drizzle"
	"github.com/pgairlock/pgairlock/pkg/engine/source/flyway"
	"github.com/pgairlock/pgairlock/pkg/engine/source/prisma"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// Adapters is the registry of supported migration tools, keyed by tool name.
var Adapters = map[string]source.Adapter{
	"drizzle": drizzle.Adapter{},
	"flyway":  flyway.Adapter{},
	"prisma":  prisma.Adapter{},
}

// Tools lists the supported tool names, sorted.
func Tools() []string {
	out := make([]string, 0, len(Adapters))
	for name := range Adapters {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// Limits of a source sent as files (REST, MCP).
const (
	MaxFiles      = 1000
	MaxFileBytes  = 256 << 10 // as a single migration file
	MaxTotalBytes = 8 << 20
)

// Spec is a migration source's settings, as the CLI flags, the REST body and
// the MCP input name them. The zero Pending is "all".
type Spec struct {
	Tool        string `json:"tool"`
	ToolVersion string `json:"tool_version,omitempty"`
	Pending     string `json:"pending,omitempty"`
	PrismaParse string `json:"prisma_parse,omitempty"`
	// Dir is the migrations directory inside the files' virtual root (files
	// only; default the root). Lockfiles and package.json are found from it
	// upwards, up to the virtual root, as from --dir up to the repository root.
	Dir string `json:"dir,omitempty"`
}

// Resolve validates the settings and returns the adapter and its options
// (without Dir). Errors name the setting as the REST and MCP inputs do.
func (s Spec) Resolve() (source.Adapter, source.Options, error) {
	if s.Tool == "" {
		return nil, source.Options{}, fmt.Errorf("tool is required (supported: %s)", strings.Join(Tools(), ", "))
	}
	a, ok := Adapters[s.Tool]
	if !ok {
		return nil, source.Options{}, fmt.Errorf("unknown migration tool %q (supported: %s)", s.Tool, strings.Join(Tools(), ", "))
	}
	opts, err := s.options()
	return a, opts, err
}

// options validates the settings other than the tool's name.
func (s Spec) options() (source.Options, error) {
	p, err := source.ParsePending(s.Pending)
	if err != nil {
		return source.Options{}, err
	}
	if s.PrismaParse != "" && s.Tool != "prisma" {
		return source.Options{}, errors.New("prisma_parse needs tool prisma")
	}
	pp, err := source.ParsePrismaParse(s.PrismaParse)
	if err != nil {
		return source.Options{}, err
	}
	if s.Dir != "" {
		if err := ValidPath(s.Dir); err != nil {
			return source.Options{}, fmt.Errorf("dir: %v", err)
		}
	}
	return source.Options{ToolVersion: s.ToolVersion, Pending: p, PrismaParse: pp}, nil
}

// LoadDir reads the migrations under dir (the CLI and the Action) with the
// adapter a, which the caller selected for s.Tool.
func LoadDir(a source.Adapter, s Spec, dir string) (source.Result, error) {
	return LoadDirApplied(a, s, dir, nil)
}

// LoadDirApplied is LoadDir with the tool's history already read (pending
// "history"): the applied set the adapter selects against.
func LoadDirApplied(a source.Adapter, s Spec, dir string, applied *source.History) (source.Result, error) {
	opts, err := s.options()
	if err != nil {
		return source.Result{}, err
	}
	opts.Dir = dir
	opts.Pending.Applied = applied
	if err := needsHistory(opts.Pending); err != nil {
		return source.Result{}, err
	}
	return a.Load(opts)
}

// needsHistory refuses pending "history" without the history read from the
// lab: REST and MCP cannot read it, and an adapter given no history must never
// fall back to selecting every migration (review of #305).
func needsHistory(p source.Pending) error {
	if p.History && p.Applied == nil {
		return errors.New(`pending "history" needs the tool's history table read from the lab (the CLI's --pending history); it is not available here: use "all" or "after:<id>"`)
	}
	return nil
}

// ValidPath accepts a relative, slash-separated, clean path of valid UTF-8
// names: no absolute path, drive, backslash, NUL, "." or ".." element, empty
// element, or .git element (the virtual root's boundary marker).
func ValidPath(p string) error {
	switch {
	case p == "":
		return errors.New("empty path")
	case !utf8.ValidString(p):
		return fmt.Errorf("path %q is not valid UTF-8", p)
	case strings.ContainsAny(p, "\\\x00:"):
		return fmt.Errorf("path %q contains a backslash, a colon or NUL", p)
	case strings.HasPrefix(p, "/"):
		return fmt.Errorf("path %q is absolute", p)
	}
	for _, el := range strings.Split(p, "/") {
		switch el {
		case "", ".", "..":
			return fmt.Errorf("path %q has an empty, . or .. element", p)
		case ".git":
			return fmt.Errorf("path %q has a .git element", p)
		}
	}
	return nil
}

// ValidFiles checks the paths and the limits of a source sent as files.
func ValidFiles(files map[string][]byte) error {
	if len(files) == 0 {
		return errors.New("a migration source needs at least one file")
	}
	if len(files) > MaxFiles {
		return fmt.Errorf("a migration source is limited to %d files", MaxFiles)
	}
	total := 0
	for _, p := range slices.Sorted(mapsKeys(files)) {
		if err := ValidPath(p); err != nil {
			return err
		}
		if len(files[p]) > MaxFileBytes {
			return fmt.Errorf("file %s is larger than %d bytes", p, MaxFileBytes)
		}
		total += len(files[p])
		// A path that is also a parent of another path cannot be both.
		for dir := path.Dir(p); dir != "."; dir = path.Dir(dir) {
			if _, ok := files[dir]; ok {
				return fmt.Errorf("path %s is both a file and a directory", dir)
			}
		}
	}
	if total > MaxTotalBytes {
		return fmt.Errorf("a migration source is limited to %d bytes in all", MaxTotalBytes)
	}
	return nil
}

func mapsKeys(m map[string][]byte) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// LoadFiles writes files (path → content, relative to a virtual root) into a
// new temporary directory, reads the migrations under s.Dir there with the
// tool's adapter, and removes the directory. The root holds an empty .git
// directory so that the adapters' upward search stops at the root. Paths in
// the result and in a *source.SemanticsError are relative to s.Dir, as with
// LoadDir.
func LoadFiles(s Spec, files map[string][]byte) (source.Result, error) {
	a, opts, err := s.Resolve()
	if err != nil {
		return source.Result{}, err
	}
	if err := needsHistory(opts.Pending); err != nil {
		return source.Result{}, err
	}
	if err := ValidFiles(files); err != nil {
		return source.Result{}, err
	}
	tmp, err := os.MkdirTemp("", "pgairlock-source-")
	if err != nil {
		return source.Result{}, err
	}
	defer os.RemoveAll(tmp)
	root, err := os.OpenRoot(tmp) // writes cannot leave tmp, whatever the path
	if err != nil {
		return source.Result{}, err
	}
	defer root.Close()
	if err := root.Mkdir(".git", 0o700); err != nil {
		return source.Result{}, err
	}
	for p, body := range files {
		if dir := path.Dir(p); dir != "." {
			if err := root.MkdirAll(dir, 0o700); err != nil {
				return source.Result{}, fmt.Errorf("path %s: %v", p, err)
			}
		}
		f, err := root.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return source.Result{}, fmt.Errorf("path %s: %v", p, err)
		}
		_, werr := f.Write(body)
		if cerr := f.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			return source.Result{}, werr
		}
	}
	dir := tmp
	if s.Dir != "" {
		dir = filepath.Join(tmp, filepath.FromSlash(s.Dir))
	}
	return LoadDir(a, s, dir)
}

// Description is the v2 manifest's and proof's description of a script.
type Description struct {
	Source    proof.Source
	Segments  []proof.ScriptSegment
	ScriptSHA string
}

// Describe is the script's description, exactly as the rehearsal records it.
func Describe(res source.Result) (Description, error) {
	src, segs, sha, err := rehearse.DescribeScript(res)
	return Description{Source: src, Segments: segs, ScriptSHA: sha}, err
}
