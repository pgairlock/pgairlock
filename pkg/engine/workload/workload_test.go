package workload

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const valid = `seed: 0
offered_qps: 100
concurrency: 4
hot_tables: [customers]
mix:
  - name: read_customer
    sql: SELECT name FROM customers WHERE id = $1
    weight: 100
    params:
      - generator: uniform_int
        min: 1
        max: 50000
`

func loadText(t *testing.T, s string) (Config, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "workload.yaml")
	if err := os.WriteFile(path, []byte(s), 0600); err != nil {
		t.Fatal(err)
	}
	return Load(path)
}

func TestLoadValid(t *testing.T) {
	c, err := loadText(t, valid)
	if err != nil {
		t.Fatal(err)
	}
	if c.Seed != 0 || c.OfferedQPS != 100 || c.Concurrency != 4 || len(c.Mix) != 1 || c.Mix[0].Params[0].Max != 50000 {
		t.Fatalf("unexpected config: %+v", c)
	}
	for _, s := range []string{
		strings.ReplaceAll(valid, "100", "1000000"),
		strings.Replace(valid, "concurrency: 4", "concurrency: 1024", 1),
		strings.Replace(valid, "seed: 0", "seed: 9223372036854775807", 1),
	} {
		// Keep mix weights at 100 when exercising the QPS ceiling.
		s = strings.Replace(s, "weight: 1000000", "weight: 100", 1)
		if _, err := loadText(t, s); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLoadInvalid(t *testing.T) {
	cases := map[string]string{
		"empty": "", "malformed": "[", "unknown": valid + "typo: 1\n",
		"nested unknown":    strings.Replace(valid, "weight:", "wieght:", 1),
		"parameter unknown": strings.Replace(valid, "max:", "maximum:", 1),
		"duplicate":         valid + "seed: 2\n", "multiple documents": valid + "---\n{}\n",
		"trailing null document": valid + "---\n", "missing seed": strings.Replace(valid, "seed: 0\n", "", 1),
		"null seed":            strings.Replace(valid, "seed: 0", "seed: null", 1),
		"negative seed":        strings.Replace(valid, "seed: 0", "seed: -1", 1),
		"overflow seed":        strings.Replace(valid, "seed: 0", "seed: 9223372036854775808", 1),
		"zero qps":             strings.Replace(valid, "offered_qps: 100", "offered_qps: 0", 1),
		"high qps":             strings.Replace(valid, "offered_qps: 100", "offered_qps: 1000001", 1),
		"fractional qps":       strings.Replace(valid, "offered_qps: 100", "offered_qps: 1.5", 1),
		"nan qps":              strings.Replace(valid, "offered_qps: 100", "offered_qps: .nan", 1),
		"missing concurrency":  strings.Replace(valid, "concurrency: 4\n", "", 1),
		"negative concurrency": strings.Replace(valid, "concurrency: 4", "concurrency: -1", 1),
		"high concurrency":     strings.Replace(valid, "concurrency: 4", "concurrency: 1025", 1),
		"empty tables":         strings.Replace(valid, "[customers]", "[]", 1),
		"duplicate tables":     strings.Replace(valid, "[customers]", "[customers, customers]", 1),
		"blank table":          strings.Replace(valid, "[customers]", "[' ']", 1),
		"empty mix":            "seed: 0\noffered_qps: 1\nconcurrency: 1\nhot_tables: [customers]\nmix: []\n",
		"zero weight":          strings.Replace(valid, "weight: 100", "weight: 0", 1),
		"negative weight":      strings.Replace(valid, "weight: 100", "weight: -1", 1),
		"wrong total":          strings.Replace(valid, "weight: 100", "weight: 99", 1),
		"high weight":          strings.Replace(valid, "weight: 100", "weight: 101", 1),
		"blank name":           strings.Replace(valid, "name: read_customer", "name: ' '", 1),
		"blank sql":            strings.Replace(valid, "sql: SELECT name FROM customers WHERE id = $1", "sql: ''", 1),
		"generator":            strings.Replace(valid, "uniform_int", "unknown", 1),
		"reversed range":       strings.Replace(valid, "min: 1", "min: 50001", 1),
		"negative range":       strings.Replace(valid, "min: 1", "min: -1", 1),
		"missing bound":        strings.Replace(valid, "        min: 1\n", "", 1),
	}
	for name, s := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := loadText(t, s); err == nil {
				t.Fatal("accepted invalid workload")
			}
		})
	}
	if _, err := Load(filepath.Join(t.TempDir(), "missing.yaml")); err == nil {
		t.Fatal("accepted missing file")
	}
}

func TestShaCanonical(t *testing.T) {
	a, err := loadText(t, valid)
	if err != nil {
		t.Fatal(err)
	}
	b, err := loadText(t, strings.Replace(valid, "seed: 0\n", "", 1)+"seed: 0 # reordered\n")
	if err != nil {
		t.Fatal(err)
	}
	if a.Sha() != b.Sha() || len(a.Sha()) != 64 {
		t.Fatal("SHA must be stable hexadecimal SHA-256")
	}
	for _, pair := range [][2]string{{"seed: 0", "seed: 1"}, {"offered_qps: 100", "offered_qps: 101"}, {"concurrency: 4", "concurrency: 5"}, {"SELECT name", "SELECT id"}, {"max: 50000", "max: 49999"}, {"[customers]", "[other]"}, {"read_customer", "read_other"}} {
		c, err := loadText(t, strings.Replace(valid, pair[0], pair[1], 1))
		if err != nil {
			t.Fatal(err)
		}
		if c.Sha() == a.Sha() {
			t.Fatalf("hash ignored %s", pair[0])
		}
	}
}

func TestLabWorkload(t *testing.T) {
	if _, err := Load("../../../lab/workload.yaml"); err != nil {
		t.Fatal(err)
	}
}

func TestMixWeightsAndIdentity(t *testing.T) {
	second := `  - name: write_customer
    sql: UPDATE customers SET name = name WHERE id = $1
    weight: 20
    params:
      - generator: uniform_int
        min: 1
        max: 50000
`
	input := strings.Replace(valid, "weight: 100", "weight: 80", 1) + second
	original, err := loadText(t, input)
	if err != nil {
		t.Fatal(err)
	}
	changed, err := loadText(t, strings.ReplaceAll(strings.ReplaceAll(input, "weight: 80", "weight: 70"), "weight: 20", "weight: 30"))
	if err != nil {
		t.Fatal(err)
	}
	if original.Sha() == changed.Sha() {
		t.Fatal("hash ignored mix weights")
	}
	for _, s := range []string{
		strings.Replace(input, "write_customer", "read_customer", 1),
		strings.Replace(input, "weight: 20", "weight: 21", 1),
		strings.Replace(input, "weight: 20", "weight: 19", 1),
		strings.Replace(valid, "weight: 100", "weight: 100\n    weight: 100", 1),
		strings.Replace(valid, "min: 1", "min: 1.5", 1),
		strings.Replace(valid, "max: 50000", "max: null", 1),
		strings.Replace(valid, "[customers]", "[true]", 1),
		strings.Replace(valid, "seed: 0", "seed: &seed 0", 1) + "alias: *seed\n",
	} {
		if _, err := loadText(t, s); err == nil {
			t.Fatalf("accepted invalid input:\n%s", s)
		}
	}
}

// A replay worker reuses its connection, so a template must be exactly one
// statement and must not control transactions: an explicit transaction cut
// short by statement_timeout would leave the connection aborted (25P02).
func TestLoadRejectsMultiStatementAndTransactionControl(t *testing.T) {
	sqlLine := "sql: SELECT name FROM customers WHERE id = $1"
	for name, sql := range map[string]string{
		"batch":             "'BEGIN; SELECT pg_sleep(2); COMMIT'",
		"two selects":       "'SELECT 1; SELECT $1'",
		"begin":             "BEGIN",
		"start transaction": "start transaction",
		"commit":            "'COMMIT;'",
		"end":               "END",
		"rollback":          "ROLLBACK",
		"abort":             "abort",
		"savepoint":         "SAVEPOINT s",
		"release":           "RELEASE SAVEPOINT s",
		"prepare txn":       "PREPARE TRANSACTION 'x'",
		"after comment":     `"/* c */ -- line\n  BEGIN"`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := loadText(t, strings.Replace(valid, sqlLine, "sql: "+sql, 1))
			if err == nil || !strings.Contains(err.Error(), "read_customer") {
				t.Fatalf("got %v, want a rejection naming the query", err)
			}
		})
	}
	for name, sql := range map[string]string{
		"trailing semicolon":  "'SELECT name FROM customers WHERE id = $1;  '",
		"semicolon in string": `'SELECT ''a;b'' FROM customers WHERE id = $1'`,
		"semicolon in ident":  `'SELECT 1 AS "x;y" FROM customers WHERE id = $1'`,
		"semicolon comment":   "'SELECT 1 FROM customers WHERE id = $1 -- a; b'",
		"semicolon block":     "'SELECT /* a; b */ 1 FROM customers WHERE id = $1'",
		"dollar quoted":       "'SELECT $q$a;b$q$ FROM customers WHERE id = $1'",
		"begin in string":     "'SELECT ''BEGIN'' FROM customers WHERE id = $1'",
		"ending column":       "'SELECT ending FROM customers WHERE id = $1'",
		"update":              "UPDATE customers SET name = name WHERE id = $1",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := loadText(t, strings.Replace(valid, sqlLine, "sql: "+sql, 1)); err != nil {
				t.Fatal(err)
			}
		})
	}
}
