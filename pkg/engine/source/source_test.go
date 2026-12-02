package source

import "testing"

func TestParsePending(t *testing.T) {
	for in, want := range map[string]Pending{
		"":        {},
		"all":     {},
		"after:3": {After: "3"},
		"history": {History: true},
	} {
		got, err := ParsePending(in)
		if err != nil || got.After != want.After || got.History != want.History || got.Applied != nil {
			t.Errorf("ParsePending(%q) = %+v, %v; want %+v", in, got, err, want)
		}
	}
	for _, in := range []string{"after:", "History", "history:x", "none"} {
		if _, err := ParsePending(in); err == nil {
			t.Errorf("ParsePending(%q): want an error", in)
		}
	}
}
