package probe

import (
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestSplitQualified(t *testing.T) {
	for in, want := range map[string]pgx.Identifier{
		"customer_interactions":        {"customer_interactions"},
		"public.orders":                {"public", "orders"},
		`"my.schema"."t""x"`:           {"my.schema", `t"x`},
		`public."a; DROP TABLE b; --"`: {"public", "a; DROP TABLE b; --"},
		"\"line\nbreak\"":              {"line\nbreak"},
		`plain."with""quote"`:          {"plain", `with"quote`},
	} {
		got := SplitQualified(in)
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("SplitQualified(%q) = %q, want %q", in, got, want)
		}
	}
}

// Hostile names cannot change the meaning of probe SQL: the statement is one of
// the fixed templates with the names as quoted identifiers.
func TestProbeSQLQuotesHostileIdentifiers(t *testing.T) {
	hostile := []string{`t"; DROP TABLE canary; --`, "t\n; DELETE FROM canary;\n--", `x"y`, `a--b`, `semi;colon`}
	readRe := regexp.MustCompile(`\ASELECT 1 FROM ("([^"]|"")+"\.)?"([^"]|"")+" WHERE id = \$1\z`)
	writeRe := regexp.MustCompile(`\ABEGIN; UPDATE ("([^"]|"")+"\.)?"([^"]|"")+" SET ("([^"]|"")+") = ("([^"]|"")+") WHERE id = -?[0-9]+; ROLLBACK\z`)
	for _, name := range hostile {
		for _, table := range []string{name, "public." + pgx.Identifier{name}.Sanitize()} {
			r := probeSQL(Target{Kind: Read, Table: table, Key: 7})
			if !readRe.MatchString(r) {
				t.Errorf("read probe for %q is not the fixed template: %q", table, r)
			}
			w := probeSQL(Target{Kind: Write, Table: table, Key: 7, Column: name})
			if !writeRe.MatchString(w) {
				t.Errorf("write probe for %q is not the fixed template: %q", table, w)
			}
		}
	}
}
