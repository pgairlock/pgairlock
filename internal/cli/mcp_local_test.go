package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/pgairlock/pgairlock/internal/envelope"
	"github.com/pgairlock/pgairlock/internal/mcp"
	"github.com/pgairlock/pgairlock/schema"
)

// A change request written under one project is invisible to a principal of
// another project: not found, the same as a missing id, and absent from lists.
func TestLocalBackend_OtherProjectIsNotFound(t *testing.T) {
	ctx := context.Background()
	b := &localBackend{dir: t.TempDir()}
	pa := mcp.Principal{TokenOwner: "owner", Project: "project-a"}
	pb := mcp.Principal{TokenOwner: "owner", Project: "project-b"}
	cs, err := b.ProposeChange(ctx, pa, mcp.ProposeInput{Title: "a's change",
		Files: []mcp.ProposedFile{{Name: "V1__a.sql", Role: "forward", SQL: "SELECT 1;"}}})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := schema.Example("proof-green.json") // as if rehearsed under project-a
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b.changesDir(), cs.ID, "proof.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	isNotFound := func(what string, err error) {
		t.Helper()
		var me *mcp.Error
		if !errors.As(err, &me) || me.Code != envelope.CodeNotFound {
			t.Errorf("%s from another project: %v, want not_found", what, err)
		}
	}
	_, err = b.GetProof(ctx, pb, cs.ID)
	isNotFound("get_proof", err)
	_, err = b.RehearseChange(ctx, pb, cs.ID) // refused before the lab is touched
	isNotFound("rehearse_change", err)
	if list, err := b.ListChanges(ctx, pb, ""); err != nil || len(list) != 0 {
		t.Errorf("list_changes from another project: %v %v, want empty", list, err)
	}
	if list, err := b.ListChanges(ctx, pa, ""); err != nil || len(list) != 1 || list[0].ID != cs.ID {
		t.Errorf("list_changes from its own project: %v %v", list, err)
	}
	if pr, err := b.GetProof(ctx, pa, cs.ID); err != nil || pr.ProofDigest == "" {
		t.Errorf("get_proof in its own project: %v", err)
	}
}
