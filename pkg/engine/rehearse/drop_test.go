package rehearse

import (
	"errors"
	"strings"
	"testing"
)

// Issue #101: a clone whose drop fails is reported in the proof as a warning
// citing an errored observation, instead of being discarded until the next
// run finds it as a leftover. A successful drop records nothing.
func TestRecordedDropReportsAFailedDrop(t *testing.T) {
	r := &run{b: &book{}}
	ok := r.recordedDrop("pgairlock_clone_x_perf_1", func() error { return nil })
	if err := ok(); err != nil || len(r.warnings) != 0 || len(r.b.obs) != 0 {
		t.Fatalf("successful drop: err=%v warnings=%v obs=%v, want nothing recorded", err, r.warnings, r.b.obs)
	}

	boom := errors.New("database is being accessed by other users")
	failing := r.recordedDrop("pgairlock_clone_x_perf_2", func() error { return boom })
	if err := failing(); !errors.Is(err, boom) {
		t.Fatalf("the drop error must still be returned to the caller, got %v", err)
	}
	if len(r.b.obs) != 1 {
		t.Fatalf("want one observation for the failed drop, got %+v", r.b.obs)
	}
	o := r.b.obs[0]
	if o.Type != "clone_drop_failed" || o.Subject != "pgairlock_clone_x_perf_2" || !strings.Contains(o.Error, boom.Error()) || o.Value != nil {
		t.Errorf("observation %+v, want type clone_drop_failed, the clone as subject and the error", o)
	}
	if len(r.warnings) != 1 || len(r.warnings[0].Evidence) != 1 || r.warnings[0].Evidence[0] != o.ID ||
		!strings.Contains(r.warnings[0].What, "pgairlock_clone_x_perf_2") {
		t.Errorf("warnings %+v, want one naming the clone and citing %s", r.warnings, o.ID)
	}
}
