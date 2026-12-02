package clone

import "testing"

// PostgreSQL 14 has no STRATEGY option on CREATE DATABASE (it always copies
// files, which is what FILE_COPY selects on 15 and later); sending it fails
// with 42601 "option \"strategy\" not recognized" and no clone is made.
func TestCreateDatabaseSQLByServerVersion(t *testing.T) {
	for _, tc := range []struct{ version, want string }{
		{"14.25 (Debian 14.25-1.pgdg13+1)", `CREATE DATABASE "c" TEMPLATE "t"`},
		{"15.20 (Debian 15.20-1.pgdg13+1)", `CREATE DATABASE "c" TEMPLATE "t" STRATEGY FILE_COPY`},
		{"17.12", `CREATE DATABASE "c" TEMPLATE "t" STRATEGY FILE_COPY`},
		{"18.7 (Debian 18.7-1.pgdg13+5)", `CREATE DATABASE "c" TEMPLATE "t" STRATEGY FILE_COPY`},
		{"19devel", `CREATE DATABASE "c" TEMPLATE "t" STRATEGY FILE_COPY`},
		// Unknown version: keep the explicit strategy, so an old server fails loudly
		// instead of silently cloning with a different strategy.
		{"", `CREATE DATABASE "c" TEMPLATE "t" STRATEGY FILE_COPY`},
	} {
		if got := createDatabaseSQL(tc.version, "c", "t"); got != tc.want {
			t.Errorf("server_version %q: got %q, want %q", tc.version, got, tc.want)
		}
	}
}

func TestCreateDatabaseSQLQuotesIdentifiers(t *testing.T) {
	got := createDatabaseSQL("14.1", `x"; DROP DATABASE y; --`, `t"t`)
	if want := `CREATE DATABASE "x""; DROP DATABASE y; --" TEMPLATE "t""t"`; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
