// Command packaging builds the npm packages and Python wheels from the release archives (#235).
//
//	go run ./packaging -dist DIR -version 1.2.3 -out DIR
//
// DIR holds the archives and checksums.txt, as GoReleaser writes them and the GitHub release serves them.
// Every archive is verified against checksums.txt before anything is written, and the binary is copied
// unchanged. npm uses one package name: the platform binaries are versions of pgairlock
// (1.2.3-linux-x64), which the main package installs through aliased optional dependencies. One name needs
// one trusted publisher and no npm organization.
package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	summary = "Rehearse Postgres migrations on a lab clone and produce a Change Proof"
	repoURL = "https://github.com/pgairlock/pgairlock"
)

//go:embed launcher.js
var launcher []byte

//go:embed package-readme.md
var readme string

// platform maps a release archive to the names npm and Python use for the same machine.
type platform struct{ release, nodeOS, nodeCPU, wheelTag string }

// The Linux binaries are static, so one wheel covers glibc and musl. macOS 13 is what Go 1.27 builds for.
var platforms = []platform{
	{"darwin_amd64", "darwin", "x64", "macosx_13_0_x86_64"},
	{"darwin_arm64", "darwin", "arm64", "macosx_13_0_arm64"},
	{"linux_amd64", "linux", "x64", "manylinux_2_17_x86_64.manylinux2014_x86_64.musllinux_1_1_x86_64"},
	{"linux_arm64", "linux", "arm64", "manylinux_2_17_aarch64.manylinux2014_aarch64.musllinux_1_1_aarch64"},
}

func archiveName(version string, p platform) string {
	return "pgairlock_" + version + "_" + p.release + ".tar.gz"
}

var (
	versionRE    = regexp.MustCompile(`\A((?:0|[1-9]\d*)(?:\.(?:0|[1-9]\d*)){2})(?:-(.+))?\z`)
	prereleaseRE = regexp.MustCompile(`\A(alpha|beta|rc)\.?(0|[1-9]\d*)\z`)
	snapshotRE   = regexp.MustCompile(`\Asnapshot\.([0-9a-f]+)\z`)
)

// pep440 maps a release version to its Python spelling. Snapshots become local versions, which PyPI refuses.
// Anything else is an error: a guessed mapping could order versions wrongly and cannot be taken back.
func pep440(version string) (string, error) {
	m := versionRE.FindStringSubmatch(version)
	if m == nil {
		return "", fmt.Errorf("version %q is not X.Y.Z[-prerelease]", version)
	}
	if m[2] == "" {
		return m[1], nil
	}
	if p := prereleaseRE.FindStringSubmatch(m[2]); p != nil {
		return m[1] + map[string]string{"alpha": "a", "beta": "b", "rc": "rc"}[p[1]] + p[2], nil
	}
	if s := snapshotRE.FindStringSubmatch(m[2]); s != nil {
		return m[1] + ".dev0+g" + s[1], nil
	}
	return "", fmt.Errorf("pre-release %q has no PEP 440 form (use alpha.N, beta.N or rc.N)", m[2])
}

type file struct {
	name string
	mode int64
	body []byte
}

func build(dist, version, out string) error {
	pyVersion, err := pep440(version)
	if err != nil {
		return err
	}
	// A snapshot commit of digits only with a leading zero is not valid semver.
	npmVersion := strings.Replace(version, "-snapshot.", "-snapshot.g", 1)

	packages := map[string][]byte{}
	aliases := map[string]string{}
	var license []byte
	for _, p := range platforms {
		archive := archiveName(version, p)
		contents, err := verifiedArchive(dist, archive)
		if err != nil {
			return err
		}
		binary := contents["pgairlock"]
		license = contents["LICENSE"]
		if len(binary) == 0 || len(license) == 0 {
			return fmt.Errorf("%s has no pgairlock or LICENSE at the root", archive)
		}

		suffix := p.nodeOS + "-" + p.nodeCPU
		aliases["pgairlock-"+suffix] = "npm:pgairlock@" + npmVersion + "-" + suffix
		manifest := npmManifest(npmVersion + "-" + suffix)
		manifest["os"], manifest["cpu"] = []string{p.nodeOS}, []string{p.nodeCPU}
		tgz, err := npmPackage(manifest, license, file{"bin/pgairlock", 0o755, binary})
		if err != nil {
			return err
		}
		packages["npm/pgairlock-"+npmVersion+"-"+suffix+".tgz"] = tgz

		whl, err := wheel(pyVersion, p.wheelTag, license, binary)
		if err != nil {
			return err
		}
		packages["pypi/pgairlock-"+pyVersion+"-py3-none-"+p.wheelTag+".whl"] = whl
	}

	manifest := npmManifest(npmVersion)
	manifest["bin"] = map[string]string{"pgairlock": "bin/pgairlock.js"}
	manifest["engines"] = map[string]string{"node": ">=18"}
	manifest["optionalDependencies"] = aliases
	tgz, err := npmPackage(manifest, license, file{"bin/pgairlock.js", 0o755, launcher})
	if err != nil {
		return err
	}
	packages["npm/pgairlock-"+npmVersion+".tgz"] = tgz

	for name, body := range packages {
		path := filepath.Join(out, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, body, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// verifiedArchive returns the files of a release archive whose SHA-256 matches checksums.txt.
func verifiedArchive(dist, name string) (map[string][]byte, error) {
	sums, err := os.ReadFile(filepath.Join(dist, "checksums.txt"))
	if err != nil {
		return nil, err
	}
	var want string
	for line := range strings.Lines(string(sums)) {
		if f := strings.Fields(line); len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			want = f[0]
		}
	}
	if want == "" {
		return nil, fmt.Errorf("%s is not listed in checksums.txt", name)
	}
	b, err := os.ReadFile(filepath.Join(dist, name))
	if err != nil {
		return nil, err
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(b)); got != want {
		return nil, fmt.Errorf("checksum mismatch for %s (expected %s, got %s)", name, want, got)
	}
	gz, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{}
	for tr := tar.NewReader(gz); ; {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return files, nil
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if files[h.Name], err = io.ReadAll(tr); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
}

func npmManifest(version string) map[string]any {
	return map[string]any{
		"name": "pgairlock", "version": version, "description": summary, "license": "Apache-2.0", "homepage": repoURL,
		// npm trusted publishing requires repository.url to match the GitHub repository.
		"repository": map[string]string{"type": "git", "url": "git+" + repoURL + ".git"},
	}
}

// npmPackage writes the tarball that `npm pack` would, without depending on npm.
func npmPackage(manifest map[string]any, license []byte, bin file) ([]byte, error) {
	pkg, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range []file{{"package.json", 0o644, pkg}, {"README.md", 0o644, []byte(readme)}, {"LICENSE", 0o644, license}, bin} {
		if err := tw.WriteHeader(&tar.Header{Name: "package/" + f.name, Mode: f.mode, Size: int64(len(f.body))}); err != nil {
			return nil, err
		}
		if _, err := tw.Write(f.body); err != nil {
			return nil, err
		}
	}
	if err := errors.Join(tw.Close(), gz.Close()); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// wheel writes a binary wheel: installers copy data/scripts/pgairlock to the environment's bin directory.
func wheel(version, tags string, license, binary []byte) ([]byte, error) {
	info := "pgairlock-" + version + ".dist-info/"
	meta := "Metadata-Version: 2.4\nName: pgairlock\nVersion: " + version + "\nSummary: " + summary +
		"\nLicense-Expression: Apache-2.0\nLicense-File: LICENSE\nProject-URL: Repository, " + repoURL +
		"\nRequires-Python: >=3.8\nDescription-Content-Type: text/markdown\n\n" + readme
	wheelMeta := "Wheel-Version: 1.0\nGenerator: pgairlock-packaging\nRoot-Is-Purelib: false\n"
	for tag := range strings.SplitSeq(tags, ".") {
		wheelMeta += "Tag: py3-none-" + tag + "\n"
	}
	files := []file{
		{"pgairlock-" + version + ".data/scripts/pgairlock", 0o755, binary},
		{info + "licenses/LICENSE", 0o644, license},
		{info + "METADATA", 0o644, []byte(meta)},
		{info + "WHEEL", 0o644, []byte(wheelMeta)},
	}
	var record strings.Builder
	for _, f := range files {
		sum := sha256.Sum256(f.body)
		fmt.Fprintf(&record, "%s,sha256=%s,%d\n", f.name, base64.RawURLEncoding.EncodeToString(sum[:]), len(f.body))
	}
	record.WriteString(info + "RECORD,,\n")
	files = append(files, file{info + "RECORD", 0o644, []byte(record.String())})

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		h := &zip.FileHeader{Name: f.name, Method: zip.Deflate}
		h.SetMode(os.FileMode(f.mode))
		w, err := zw.CreateHeader(h)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(f.body); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func main() {
	dist := flag.String("dist", "dist", "directory with the release archives and checksums.txt")
	version := flag.String("version", "", "release version without the leading v")
	out := flag.String("out", "", "output directory; npm/ and pypi/ are created in it")
	flag.Parse()
	if *out == "" {
		fmt.Fprintln(os.Stderr, "packaging: -out is required")
		os.Exit(2)
	}
	if err := build(*dist, *version, *out); err != nil {
		fmt.Fprintln(os.Stderr, "packaging:", err)
		os.Exit(1)
	}
}
