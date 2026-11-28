package proof

import (
	"strings"
	"testing"
)

func TestValidateAINotes(t *testing.T) {
	tests := []struct {
		name    string
		notes   []AINote
		wantErr []string // substrings that must appear in the error
	}{
		{"no notes", nil, nil},
		{"all cites exist", []AINote{{Text: "Writes stalled 40 ms.", Cites: []string{"O-1", "O-2"}}}, nil},
		{"unknown cite names the note", []AINote{
			{Text: "fine", Cites: []string{"O-1"}},
			{Text: "The index build blocked writes", Cites: []string{"O-1", "O-77"}},
		}, []string{"ai_notes[1]", "The index build blocked writes", "O-77"}},
		{"note without cites", []AINote{{Text: "trust me", Cites: nil}}, []string{"ai_notes[0]", "trust me", "no citation"}},
		{"several bad notes all reported", []AINote{
			{Text: "a", Cites: []string{"O-8"}},
			{Text: "b", Cites: []string{"X-1"}},
		}, []string{"ai_notes[0]", "O-8", "ai_notes[1]", "X-1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := greenProof()
			p.AINotes = tt.notes
			err := ValidateAINotes(p)
			if len(tt.wantErr) == 0 {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			for _, s := range tt.wantErr {
				if !strings.Contains(err.Error(), s) {
					t.Errorf("error %q does not mention %q", err, s)
				}
			}
		})
	}
}
