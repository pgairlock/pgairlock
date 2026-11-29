package policy

import "testing"

// Only a new DSN changes which database an approval would run against; a
// display-name or system-identifier edit alone revokes nothing.
func TestConnectionEditRevokesApprovals(t *testing.T) {
	cases := []struct {
		name            string
		env, dsn, sysID bool
		want            bool
	}{
		{"name only", true, false, false, false},
		{"system identifier only", false, false, true, false},
		{"dsn", false, true, false, true},
		{"name and dsn", true, true, false, true},
		{"nothing", false, false, false, false},
	}
	for _, c := range cases {
		if got := ConnectionEditRevokesApprovals(c.env, c.dsn, c.sysID); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestRevocableStatus(t *testing.T) {
	for _, s := range AllStatuses {
		want := s == Approved || s == ApprovedWithException // live, not yet executed (deployed is excluded)
		if got := ApprovalRevocable(s); got != want {
			t.Errorf("%s: %v, want %v", s, got, want)
		}
	}
}
