// Package npm reads the few facts the Node.js migration adapters need from a
// project: the locked version of a package (package-lock.json, pnpm-lock.yaml,
// yarn.lock) and the dependencies declared in package.json. It parses only
// what it needs and never runs a package manager.
//
// Files are searched from a directory upwards, stopping after the directory
// that holds .git (the repository root) or at the filesystem root.
package npm

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Found is a file found at or above the start directory.
type Found struct {
	Path string // as opened
	Rel  string // slash-separated, relative to the start directory
	Data []byte
}

// lockfiles are the lockfiles read, in the order their versions are reported.
var lockfiles = []string{"package-lock.json", "pnpm-lock.yaml", "yarn.lock"}

// Version returns the version of pkg locked in the nearest directory at or
// above dir that holds a lockfile, and the lockfile it came from. No lockfile,
// or a lockfile without pkg, is ("", nil, nil). Several versions of pkg, or
// lockfiles in that directory that disagree, are an error.
func Version(dir, pkg string) (string, *Found, error) {
	var found []*Found
	err := walkUp(dir, func(d string) (bool, error) {
		for _, name := range lockfiles {
			f, err := read(dir, filepath.Join(d, name))
			if err != nil {
				return false, err
			}
			if f != nil {
				found = append(found, f)
			}
		}
		return len(found) > 0, nil
	})
	if err != nil {
		return "", nil, err
	}
	version, from := "", (*Found)(nil)
	for _, f := range found {
		vs, err := locked(filepath.Base(f.Path), f.Data, pkg)
		if err != nil {
			return "", nil, fmt.Errorf("%s: %v", f.Rel, err)
		}
		switch {
		case len(vs) > 1:
			return "", nil, fmt.Errorf("%s locks several versions of %s (%s); declare the one that runs the migrations", f.Rel, pkg, strings.Join(vs, ", "))
		case len(vs) == 0:
		case from == nil:
			version, from = vs[0], f
		case vs[0] != version:
			return "", nil, fmt.Errorf("%s locks %s %s but %s locks %s", from.Rel, pkg, version, f.Rel, vs[0])
		}
	}
	return version, from, nil
}

// Dependencies returns the dependencies and devDependencies of the nearest
// package.json at or above dir. No package.json is (nil, nil, nil).
func Dependencies(dir string) (map[string]string, *Found, error) {
	var f *Found
	err := walkUp(dir, func(d string) (bool, error) {
		var err error
		f, err = read(dir, filepath.Join(d, "package.json"))
		return f != nil, err
	})
	if err != nil || f == nil {
		return nil, nil, err
	}
	var pj struct {
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if err := json.Unmarshal(f.Data, &pj); err != nil {
		return nil, nil, fmt.Errorf("%s: %v", f.Rel, err)
	}
	deps := map[string]string{}
	for k, v := range pj.DevDependencies {
		deps[k] = v
	}
	for k, v := range pj.Dependencies {
		deps[k] = v
	}
	return deps, f, nil
}

// walkUp calls visit for dir and each parent until visit reports done, the
// directory holding .git has been visited, or the root is reached.
func walkUp(dir string, visit func(string) (bool, error)) error {
	d, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	for {
		done, err := visit(d)
		if err != nil || done {
			return err
		}
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return nil
		}
		parent := filepath.Dir(d)
		if parent == d {
			return nil
		}
		d = parent
	}
}

func read(start, p string) (*Found, error) {
	b, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(start)
	if err != nil {
		return nil, err
	}
	rel, err := filepath.Rel(abs, p)
	if err != nil {
		return nil, err
	}
	return &Found{Path: p, Rel: filepath.ToSlash(rel), Data: b}, nil
}

// locked returns the distinct versions of pkg in one lockfile, sorted.
func locked(name string, data []byte, pkg string) ([]string, error) {
	var vs []string
	add := func(v string) {
		if v != "" && !slices.Contains(vs, v) {
			vs = append(vs, v)
		}
	}
	switch name {
	case "package-lock.json":
		// lockfileVersion 2 and 3: packages["node_modules/<pkg>"], also nested
		// copies "…/node_modules/<pkg>"; lockfileVersion 1: dependencies.
		var lf struct {
			Packages     map[string]struct{ Version string } `json:"packages"`
			Dependencies map[string]struct{ Version string } `json:"dependencies"`
		}
		if err := json.Unmarshal(data, &lf); err != nil {
			return nil, err
		}
		for k, p := range lf.Packages {
			if k == "node_modules/"+pkg || strings.HasSuffix(k, "/node_modules/"+pkg) {
				add(p.Version)
			}
		}
		if len(lf.Packages) == 0 {
			add(lf.Dependencies[pkg].Version)
		}
	case "pnpm-lock.yaml":
		// Keys of the packages and snapshots sections (lockfileVersion 9): "  <pkg>@<version>:" or
		// "  <pkg>@<version>(<peers>):", the name quoted when it is scoped.
		sc := bufio.NewScanner(bytes.NewReader(data))
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			line := sc.Text()
			if !strings.HasPrefix(line, "  ") || strings.HasPrefix(line, "   ") {
				continue
			}
			key := strings.TrimPrefix(strings.Trim(strings.TrimSuffix(strings.TrimSpace(line), ":"), "'\""), "/") // lockfileVersion 6: "/<pkg>@<version>"
			if v, ok := strings.CutPrefix(key, pkg+"@"); ok {
				v, _, _ = strings.Cut(v, "(")
				add(v)
			}
		}
	case "yarn.lock":
		// v1: `prisma@^7.10.1, prisma@7.10.1:` then `  version "7.10.1"`;
		// berry: `"prisma@npm:^7.10.1":` then `  version: 7.10.1`.
		in := false
		sc := bufio.NewScanner(bytes.NewReader(data))
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			line := sc.Text()
			if line != "" && line[0] != ' ' && line[0] != '#' {
				in = false
				for _, spec := range strings.Split(strings.TrimSuffix(line, ":"), ",") {
					if strings.HasPrefix(strings.Trim(strings.TrimSpace(spec), "\""), pkg+"@") {
						in = true
					}
				}
				continue
			}
			if v, ok := strings.CutPrefix(line, "  version"); ok && in {
				add(strings.Trim(strings.TrimSpace(strings.TrimPrefix(v, ":")), "\""))
			}
		}
	}
	slices.Sort(vs)
	return vs, nil
}
