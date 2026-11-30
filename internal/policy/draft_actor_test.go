package policy

import "testing"

func TestDraftActor(t *testing.T) {
	for _, tc := range []struct {
		name                                string
		visible, agent, author, dba, remove bool
		want                                string
	}{
		{"foreign", false, true, true, true, true, CodeNotFound},
		{"agent delete", true, true, true, true, true, CodeScopeDenied},
		{"dba agent other author", true, true, false, true, false, CodeAuthorOrDBARequired},
		{"dba human", true, false, false, true, false, ""},
		{"author agent", true, true, true, false, false, ""},
		{"other developer", true, false, false, false, false, CodeAuthorOrDBARequired},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := code(CheckDraftActor(tc.visible, tc.agent, tc.author, tc.dba, tc.remove)); got != tc.want {
				t.Fatalf("%s want %s", got, tc.want)
			}
		})
	}
}

func TestConnectionActor(t *testing.T) {
	for _, tc := range []struct {
		visible, agent, dba bool
		want                string
	}{
		{false, true, true, CodeNotFound}, {true, true, true, CodeScopeDenied}, {true, false, false, CodeRoleRequiredDBA}, {true, false, true, ""},
	} {
		if got := code(CheckConnectionActor(tc.visible, tc.agent, tc.dba)); got != tc.want {
			t.Fatalf("%+v: %s", tc, got)
		}
	}
}
