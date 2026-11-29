package plan

import "testing"

// Review #64 round 6: RESET ALL, SET ROLE, SET SESSION AUTHORIZATION and their
// RESET forms can change the effective search_path ("$user" is then another
// role's schema; RESET ALL restores a default the plan cannot see), so they end
// the confirmed {public} certainty like a search_path change.
func TestPlan_RoleAndResetAllEndThePublicSearchPath(t *testing.T) {
	for _, set := range []string{
		"RESET ALL;",
		"SET ROLE app_owner;",
		"SET LOCAL ROLE app_owner;",
		"SET SESSION AUTHORIZATION app_owner;",
		"SET SESSION AUTHORIZATION DEFAULT;",
		"RESET ROLE;",
		"RESET SESSION AUTHORIZATION;",
	} {
		p := build(set + "\nCREATE INDEX ON orders (id);\nCREATE INDEX ON public.orders (id);")
		if s := p.Statements[1]; !s.Unknown {
			t.Errorf("%s then an unqualified name: not unknown: %+v", set, s)
		}
		if s := p.Statements[2]; s.Unknown {
			t.Errorf("%s then a qualified name: unknown: %+v", set, s)
		}
	}
	if s := build("SET lock_timeout = '2s';\nCREATE INDEX ON orders (id);").Statements[1]; s.Unknown {
		t.Errorf("an unrelated SET ends the certainty: %+v", s)
	}
}
