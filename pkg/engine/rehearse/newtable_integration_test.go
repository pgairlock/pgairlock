//go:build integration

package rehearse_test

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/pgairlock/pgairlock/pkg/proof"
)

// A table the migration creates, fills and updates does not exist before it:
// the correctness trial records no before-measurement of it (none would
// succeed, 42P01), and the verdict stays what the DML makes it (amber: DML is
// not understood).
func TestCorrectness_NewTableHasNoFailedBeforeObservations(t *testing.T) {
	tbl := fmt.Sprintf("t140_new_%d_%d", os.Getpid(), time.Now().UnixNano()%1e6)
	sql := lt + "CREATE TABLE public." + tbl + " (id int PRIMARY KEY, v text);\n" +
		"INSERT INTO public." + tbl + " VALUES (1, 'a'), (2, 'b');\n" +
		"UPDATE public." + tbl + " SET v = upper(v);\n"
	p := rehearseFull(t, "V140__new_table.sql", sql, nil)
	for _, o := range p.Observations {
		if strings.Contains(o.Error, "42P01") || strings.Contains(o.Error, "does not exist") {
			t.Errorf("observation %s (%s, %s) has an error: %s", o.ID, o.Type, o.Subject, o.Error)
		}
		if o.Subject == "public."+tbl && (o.Type == "row_count_before" || o.Type == "table_checksum_before") {
			t.Errorf("before-observation %s (%s) of a table created by the migration", o.ID, o.Type)
		}
	}
	if p.Verdict != proof.VerdictAmber {
		t.Errorf("verdict %s, want amber", p.Verdict)
	}
	if got := proof.ComputeVerdict(p); got != p.Verdict {
		t.Errorf("stored verdict %s, computed %s", p.Verdict, got)
	}
}
