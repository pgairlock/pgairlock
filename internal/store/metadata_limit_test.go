//go:build integration

package store

import (
	"strings"
	"testing"
)

func TestMetadataIntentLimitAtStore(t *testing.T) {
	f := newFx(t)
	c, err := f.s.CreateChange(f.ctx, userActor(f.D), ChangeInput{ProjectID: f.PA.ID, Title: "draft", Files: []File{vFile}})
	if err != nil {
		t.Fatal(err)
	}
	intent := strings.Repeat("界", 2000)
	c, err = f.s.UpdateChangeMeta(f.ctx, userActor(f.D), c.ID, c.Version, ChangeMeta{Intent: &intent})
	if err != nil {
		t.Fatal(err)
	}
	tooLong := intent + "界"
	if _, err := f.s.UpdateChangeMeta(f.ctx, userActor(f.D), c.ID, c.Version, ChangeMeta{Intent: &tooLong}); err == nil {
		t.Fatal("accepted 2001 characters")
	}
	got, err := f.s.GetChange(f.ctx, c.ID)
	if err != nil || got.Intent != intent || got.Version != c.Version {
		t.Fatalf("refused edit changed draft: %+v %v", got, err)
	}
}
