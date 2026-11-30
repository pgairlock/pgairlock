//go:build integration

package rehearse_test

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/pkg/engine/rehearse"
	"github.com/pgairlock/pgairlock/pkg/engine/workload"
	"github.com/pgairlock/pgairlock/pkg/proof"
	"github.com/pgairlock/pgairlock/schema"
)

// T4.1/T18.4: a rehearsal with lab/workload.yaml records the declared
// workload (sha and parameters) in the manifest and the performance trial,
// says in not_checked that it was recorded, not replayed, and a manifest
// bound under it is refused by a rehearsal without it.
func TestRehearse_DeclaredWorkloadIsRecordedNotReplayed(t *testing.T) {
	wl, err := workload.Load("../../../lab/workload.yaml")
	if err != nil {
		t.Fatal(err)
	}
	a := admin(t, golden.TestOptions)
	o := rehearse.Options{Admin: a, Roles: roles(t, a), Template: golden.TestOptions.Database, ChangeID: "CR-4018", FixtureSeed: int64(golden.TestOptions.Seed),
		Forward: rehearse.File{Name: "V418__wl.sql", SQL: "SET lock_timeout = '50ms';\nALTER TABLE customer_interactions ADD COLUMN wl_note text;\n"}, HoldMS: 1500, Workload: &wl}
	ctx := context.Background()
	res, err := rehearse.Run(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	p, m := res.Proof, res.Manifest
	for name, v := range map[string]any{"proof.v1.json": p, "manifest.v1.json": m} {
		b, _ := json.Marshal(v)
		if err := schema.Validate(name, b); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, b)
		}
	}
	sha := "sha256:" + wl.Sha()
	want := &proof.Workload{Seed: 42, OfferedQPS: 100, Concurrency: 4, Mix: []proof.WorkloadQuery{{Name: "read_customer", Weight: 80}, {Name: "write_customer", Weight: 20}}}
	if m.WorkloadSHA != sha || !reflect.DeepEqual(m.Workload, want) || m.QPS != 100 || m.Concurrency != 4 {
		t.Fatalf("manifest workload %s %+v qps %d concurrency %d, want %s %+v", m.WorkloadSHA, m.Workload, m.QPS, m.Concurrency, sha, want)
	}
	if got, _ := m.ManifestSHA(); got != p.ManifestSHA {
		t.Fatalf("proof manifest_sha %s, manifest %s", p.ManifestSHA, got)
	}
	perf := false
	for _, tr := range p.Trials {
		if tr.Kind == proof.TrialPerformance {
			perf = true
			if tr.WorkloadSHA != sha || !reflect.DeepEqual(tr.Workload, want) {
				t.Fatalf("performance trial workload %s %+v", tr.WorkloadSHA, tr.Workload)
			}
		} else if tr.Workload != nil || tr.WorkloadSHA != "" {
			t.Fatalf("%s trial carries a workload: %+v", tr.Kind, tr)
		}
	}
	if !perf {
		t.Fatal("no performance trial")
	}
	// Only the probes ran: the measured workload stays the probe series, and not_checked says so.
	probesWorkloadRecorded(t, p)
	declared := false
	for _, nc := range p.NotChecked {
		declared = declared || (strings.Contains(nc.What, sha) && strings.Contains(nc.Why, "not replayed"))
	}
	if !declared {
		t.Fatalf("not_checked lacks the declared-workload entry: %+v", p.NotChecked)
	}

	// Without the workload the manifest differs, and the bound manifest is refused.
	bare := o
	bare.Workload = nil
	pm, err := rehearse.Manifest(ctx, bare)
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := pm.ManifestSHA(); s == p.ManifestSHA {
		t.Fatal("the declared workload did not change the manifest sha")
	}
	bare.Manifest = &m
	if _, err := rehearse.Run(ctx, bare); err == nil || !strings.Contains(err.Error(), "workload") {
		t.Fatalf("a manifest bound under another workload must be refused, got %v", err)
	}
}
