package render

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/proof"
)

// TestParityLockWait checks the Markdown and Concerns output of a lock_wait/v1
// proof against parity/lock-wait.json. web/src/routes/parity-lock-wait.test.tsx
// checks the console against the same file, so neither renderer can change alone.
func TestParityLockWait(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("parity", "lock-wait.json"))
	if err != nil {
		t.Fatal(err)
	}
	var want struct {
		Invariant, Note string
		Cases           []struct {
			Name, Measured, Concern string
			Status                  proof.InvariantStatus
			Set                     map[string]json.RawMessage // observation id → changed fields
		}
	}
	if err := json.Unmarshal(b, &want); err != nil {
		t.Fatal(err)
	}
	for _, c := range want.Cases {
		t.Run(c.Name, func(t *testing.T) {
			p := loadExample(t, "lock-wait")
			for i := range p.Observations {
				if set, ok := c.Set[p.Observations[i].ID]; ok {
					if err := json.Unmarshal(set, &p.Observations[i]); err != nil {
						t.Fatal(err)
					}
				}
			}
			p.Invariants[0].Status = c.Status
			md := Markdown(p)
			if note := "_" + Text(want.Note) + "_"; !strings.Contains(md, note) {
				t.Errorf("markdown lacks the note %q", note)
			}
			if cell := "| 200 ms | " + c.Measured + " |"; !strings.Contains(md, cell) {
				t.Errorf("markdown lacks %q:\n%s", cell, md)
			}
			var got []string
			for _, cn := range Concerns(p) {
				if cn.InvariantID == want.Invariant {
					got = append(got, cn.Text)
				}
			}
			if strings.Join(got, "\n") != c.Concern {
				t.Errorf("Concerns = %q, want %q", got, c.Concern)
			}
		})
	}
}
