package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pgairlock/pgairlock/internal/api"
	"github.com/pgairlock/pgairlock/internal/app"
	"github.com/pgairlock/pgairlock/internal/mcp"
	"github.com/pgairlock/pgairlock/internal/migsource"
	"github.com/pgairlock/pgairlock/pkg/engine/source"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// captureBackend records propose_change's input; everything else is unused.
type captureBackend struct {
	mcp.Backend
	in mcp.ProposeInput
}

func (c *captureBackend) ProposeChange(_ context.Context, _ mcp.Principal, in mcp.ProposeInput) (mcp.ChangeSummary, error) {
	c.in = in
	return mcp.ChangeSummary{ID: "CR-1", Status: "draft"}, nil
}

// projectFiles reads a migrations directory as path → content, the form REST
// and MCP send.
func projectFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		rel, _ := filepath.Rel(dir, p)
		out[filepath.ToSlash(rel)] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// M-AC10: the same Flyway project read through the CLI (--from/--dir, which
// the Action passes on), MCP (propose_change {tool, files}) and REST (the
// create-change source body) gives equal scripts and v2 descriptions: source,
// segments and script_sha.
func TestSourceParity_CLI_MCP_Action(t *testing.T) {
	for _, fixture := range []string{"cic", "group", "versions"} {
		t.Run(fixture, func(t *testing.T) {
			dir := filepath.Join(flywayTestdata, fixture)
			describe := func(name string, s migsource.Description, err error) migsource.Description {
				t.Helper()
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				if s.ScriptSHA == "" {
					t.Fatalf("%s: no script_sha", name)
				}
				return s
			}

			// CLI and Action: --from flyway --dir <dir> --tool-version 13.13.0.
			src := sourceFlags{from: "flyway", dir: dir, pending: "all", toolVersion: "13.13.0"}
			res, fail := src.load(context.Background(), sourceAdapters["flyway"], source.Pending{})
			if fail != nil {
				t.Fatalf("cli: %+v", fail.Error)
			}
			d, err := migsource.Describe(res)
			cli := describe("cli", d, err)

			files := projectFiles(t, dir)
			// MCP: the propose_change tool's input as the server backend stores it.
			cb := &captureBackend{}
			cs := connectMCP(t, cb)
			r, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: "propose_change", Arguments: map[string]any{
				"title": "parity", "tool": "flyway", "tool_version": "13.13.0", "files": files}})
			if err != nil || r.IsError || cb.in.Source == nil {
				t.Fatalf("mcp propose_change: %v %+v", err, r)
			}
			ms := app.SourceFromMCP(*cb.in.Source)
			mres, err := migsource.LoadFiles(ms.Spec, ms.Files)
			if err == nil {
				d, err = migsource.Describe(mres)
			}
			viaMCP := describe("mcp", d, err)

			// REST: the create-change body's source, decoded as the API decodes it.
			body, _ := json.Marshal(map[string]any{"tool": "flyway", "tool_version": "13.13.0", "files": files})
			var sb api.SourceBody
			if err := json.Unmarshal(body, &sb); err != nil {
				t.Fatal(err)
			}
			rs := api.SourceFromBody(sb)
			rres, err := migsource.LoadFiles(rs.Spec, rs.Files)
			if err == nil {
				d, err = migsource.Describe(rres)
			}
			viaREST := describe("rest", d, err)

			if !reflect.DeepEqual(res.Script, mres.Script) || !reflect.DeepEqual(res.Script, rres.Script) {
				t.Fatal("the scripts differ between the CLI, MCP and REST")
			}
			for name, got := range map[string]migsource.Description{"mcp": viaMCP, "rest": viaREST} {
				if got.ScriptSHA != cli.ScriptSHA || !reflect.DeepEqual(got, cli) {
					t.Errorf("%s description differs from the CLI's:\n got %+v\nwant %+v", name, got, cli)
				}
			}
			// And the manifests built from them are equal.
			mf := func(d migsource.Description) string {
				m := proof.Manifest{Schema: proof.SchemaManifestV2, Source: &d.Source, Segments: d.Segments, ScriptSHA: d.ScriptSHA}
				sha, err := m.ManifestSHA()
				if err != nil {
					t.Fatal(err)
				}
				return sha
			}
			if mf(cli) != mf(viaMCP) || mf(cli) != mf(viaREST) {
				t.Error("manifest sha differs")
			}
		})
	}
}

func connectMCP(t *testing.T, b mcp.Backend) *sdk.ClientSession {
	t.Helper()
	ctx := context.Background()
	st, ct := sdk.NewInMemoryTransports()
	ss, err := mcp.New(b, mcp.Config{Principal: &mcp.Principal{TokenID: "1", TokenOwner: "1", Project: "1"}}).Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}
