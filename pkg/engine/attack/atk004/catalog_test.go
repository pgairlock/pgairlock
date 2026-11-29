package atk004

import (
	"strings"
	"testing"
)

func TestDiffSnapshots(t *testing.T) {
	ref := Snapshot{
		"table:public.t":             "r|p|rls=false|force=false",
		"column:public.t.a":          "integer|notnull=true|default=|identity=|generated=|collation=",
		"index:public.t_pkey":        "CREATE UNIQUE INDEX t_pkey ON public.t USING btree (a)|valid=true",
		"constraint:public.t.t_pkey": "p|validated=true|PRIMARY KEY (a)",
	}
	if d := Diff(ref, ref); len(d) != 0 {
		t.Fatalf("identical snapshots: %v", d)
	}
	work := Snapshot{}
	for k, v := range ref {
		work[k] = v
	}
	delete(work, "index:public.t_pkey")
	work["column:public.t.b"] = "text|notnull=false|default=|identity=|generated=|collation="
	work["constraint:public.t.t_pkey"] = "p|validated=false|PRIMARY KEY (a)"
	d := Diff(work, ref)
	got := make([]string, 0, len(d))
	for _, c := range d {
		got = append(got, c.String())
	}
	want := []string{
		"extra column:public.t.b",
		"changed constraint:public.t.t_pkey (p|validated=false|PRIMARY KEY (a) -> p|validated=true|PRIMARY KEY (a))",
		"missing index:public.t_pkey",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("diff\n got %v\nwant %v", got, want)
	}
}

func TestSupportedModelIsPublished(t *testing.T) {
	doc := atk{}.Fixtures().Doc
	for _, k := range SupportedKinds {
		if !strings.Contains(doc, "`"+k+"`") {
			t.Errorf("doc.md does not list supported kind %q", k)
		}
	}
	for _, u := range []string{"comments", "grants"} {
		if !strings.Contains(strings.ToLower(doc), u) {
			t.Errorf("doc.md does not list %s as unsupported", u)
		}
	}
}
