package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const testVersion = "1.2.3-rc.1"

func fakeBinary(p platform) string { return "binary for " + p.release + "\n" }

// fakeRelease writes the four archives and checksums.txt the way GoReleaser does.
func fakeRelease(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	var sums strings.Builder
	for _, p := range platforms {
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		for name, body := range map[string]string{"LICENSE": "license\n", "pgairlock": fakeBinary(p)} {
			if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body))}); err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(tw, body); err != nil {
				t.Fatal(err)
			}
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		name := archiveName(testVersion, p)
		write(t, filepath.Join(dir, name), buf.Bytes())
		fmt.Fprintf(&sums, "%x  %s\n", sha256.Sum256(buf.Bytes()), name)
	}
	write(t, filepath.Join(dir, "checksums.txt"), []byte(sums.String()))
	return dir
}

func write(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPEP440(t *testing.T) {
	for in, want := range map[string]string{
		"0.2.0":                  "0.2.0",
		"1.2.3-rc.1":             "1.2.3rc1",
		"1.2.3-rc10":             "1.2.3rc10",
		"1.2.3-alpha.2":          "1.2.3a2",
		"1.2.3-beta.3":           "1.2.3b3",
		"0.2.1-snapshot.fe19304": "0.2.1.dev0+gfe19304", // a local version: PyPI refuses it
		"0.2.1-snapshot.0123456": "0.2.1.dev0+g0123456",
	} {
		if got, err := pep440(in); err != nil || got != want {
			t.Errorf("pep440(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "v1.2.3", "1.2", "1.2.3-rc", "1.2.3-rc.01", "1.2.3-preview.1", "1.2.3-rc.1.2", "1.2.3+x", "1.2.3\n"} {
		if got, err := pep440(in); err == nil {
			t.Errorf("pep440(%q) = %q, want an error", in, got)
		}
	}
}

func TestPlatformMapping(t *testing.T) {
	want := map[string]string{
		"darwin_amd64": "darwin x64 macosx_13_0_x86_64",
		"darwin_arm64": "darwin arm64 macosx_13_0_arm64",
		"linux_amd64":  "linux x64 manylinux_2_17_x86_64.manylinux2014_x86_64.musllinux_1_1_x86_64",
		"linux_arm64":  "linux arm64 manylinux_2_17_aarch64.manylinux2014_aarch64.musllinux_1_1_aarch64",
	}
	if len(platforms) != len(want) {
		t.Fatalf("%d platforms, want %d", len(platforms), len(want))
	}
	for _, p := range platforms {
		if got := p.nodeOS + " " + p.nodeCPU + " " + p.wheelTag; got != want[p.release] {
			t.Errorf("%s: got %q, want %q", p.release, got, want[p.release])
		}
	}
}

func TestBuildRefusesUnverifiedArchives(t *testing.T) {
	last := archiveName(testVersion, platforms[len(platforms)-1])
	for name, breakIt := range map[string]func(dir string){
		"checksum mismatch": func(dir string) {
			b, err := os.ReadFile(filepath.Join(dir, last))
			if err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(dir, last), append(b, 'x'))
		},
		"not listed in checksums.txt": func(dir string) {
			b, err := os.ReadFile(filepath.Join(dir, "checksums.txt"))
			if err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(dir, "checksums.txt"), bytes.ReplaceAll(b, []byte(last), []byte(last+".sbom.json")))
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir, out := fakeRelease(t), filepath.Join(t.TempDir(), "out")
			breakIt(dir)
			err := build(dir, testVersion, out)
			if err == nil || !strings.Contains(err.Error(), name) {
				t.Fatalf("err = %v, want %q", err, name)
			}
			if _, err := os.Stat(out); !os.IsNotExist(err) {
				t.Fatalf("packages were written although an archive did not verify (%v)", err)
			}
		})
	}
}

func TestPackagesCarryTheReleaseBinary(t *testing.T) {
	out := t.TempDir()
	if err := build(fakeRelease(t), testVersion, out); err != nil {
		t.Fatal(err)
	}
	for _, p := range platforms {
		suffix := p.nodeOS + "-" + p.nodeCPU
		files := readTgz(t, filepath.Join(out, "npm", "pgairlock-"+testVersion+"-"+suffix+".tgz"))
		if files["package/bin/pgairlock"] != fakeBinary(p) {
			t.Errorf("npm %s does not carry the release binary", suffix)
		}
		var m struct {
			Name, Version string
			OS, CPU       []string
			Scripts       map[string]string
		}
		if err := json.Unmarshal([]byte(files["package/package.json"]), &m); err != nil {
			t.Fatal(err)
		}
		if m.Name != "pgairlock" || m.Version != testVersion+"-"+suffix || m.OS[0] != p.nodeOS || m.CPU[0] != p.nodeCPU || m.Scripts != nil {
			t.Errorf("npm %s manifest: %+v", suffix, m)
		}
		checkWheel(t, filepath.Join(out, "pypi", "pgairlock-1.2.3rc1-py3-none-"+p.wheelTag+".whl"), fakeBinary(p))
	}
	main := readTgz(t, filepath.Join(out, "npm", "pgairlock-"+testVersion+".tgz"))
	var m struct {
		Version              string
		Scripts              map[string]string
		OptionalDependencies map[string]string
	}
	if err := json.Unmarshal([]byte(main["package/package.json"]), &m); err != nil {
		t.Fatal(err)
	}
	if m.Version != testVersion || m.Scripts != nil || len(m.OptionalDependencies) != len(platforms) ||
		m.OptionalDependencies["pgairlock-linux-x64"] != "npm:pgairlock@"+testVersion+"-linux-x64" {
		t.Errorf("npm main manifest: %+v", m)
	}
}

func readTgz(t *testing.T, path string) map[string]string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	gz, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for tr := tar.NewReader(gz); ; {
		h, err := tr.Next()
		if err == io.EOF {
			return files
		}
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(h.Name, "package/bin/") && h.Mode != 0o755 {
			t.Errorf("%s: %s has mode %o", path, h.Name, h.Mode)
		}
		files[h.Name] = string(body)
	}
}

func checkWheel(t *testing.T, path, binary string) {
	t.Helper()
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = zr.Close() }()
	files := map[string]string{}
	for _, f := range zr.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		files[f.Name] = string(body)
		if strings.HasSuffix(f.Name, "/scripts/pgairlock") && f.Mode().Perm() != 0o755 {
			t.Errorf("%s: mode %v", f.Name, f.Mode())
		}
	}
	if files["pgairlock-1.2.3rc1.data/scripts/pgairlock"] != binary {
		t.Errorf("%s does not carry the release binary", path)
	}
	record := files["pgairlock-1.2.3rc1.dist-info/RECORD"]
	for name, body := range files {
		sum := sha256.Sum256([]byte(body))
		line := fmt.Sprintf("%s,sha256=%s,%d\n", name, base64.RawURLEncoding.EncodeToString(sum[:]), len(body))
		if strings.HasSuffix(name, "/RECORD") {
			line = name + ",,\n"
		}
		if !strings.Contains(record, line) {
			t.Errorf("%s: RECORD lacks %q", path, line)
		}
	}
}

func TestHomebrewFormula(t *testing.T) {
	dir := fakeRelease(t)
	render := func() (string, error) {
		b, err := exec.Command("bash", "homebrew-tap/render-formula.sh", "v"+testVersion, filepath.Join(dir, "checksums.txt")).Output()
		return string(b), err
	}
	got, err := render()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range platforms {
		b, err := os.ReadFile(filepath.Join(dir, archiveName(testVersion, p)))
		if err != nil {
			t.Fatal(err)
		}
		want := fmt.Sprintf("url \"https://github.com/pgairlock/pgairlock/releases/download/v%s/%s\"\n      sha256 \"%x\"", testVersion, archiveName(testVersion, p), sha256.Sum256(b))
		if !strings.Contains(got, want) {
			t.Errorf("formula lacks\n%s\ngot\n%s", want, got)
		}
	}
	write(t, filepath.Join(dir, "checksums.txt"), []byte("nothing here\n"))
	if out, err := render(); err == nil || out != "" {
		t.Errorf("a missing checksum must fail without output, got %q, %v", out, err)
	}
}
