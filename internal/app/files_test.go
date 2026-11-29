package app

import (
	"testing"

	"github.com/pgairlock/pgairlock/internal/store"
)

func TestValidFiles_TransactionHeader(t *testing.T) {
	for _, tc := range []struct {
		name, sql           string
		transactional, want bool
	}{
		{"header", "-- pgairlock:no-transaction\nSELECT 1;", false, false},
		{"bom_header", "\ufeff-- pgairlock:no-transaction\nSELECT 1;", true, false},
		{"bom_plain", "\ufeffSELECT 1;", false, true},
		{"plain", "SELECT 1;", true, true},
		{"header_conflict", "-- pgairlock:no-transaction\nSELECT 1;", true, false},
		{"plain_conflict", "SELECT 1;", false, true},
		{"later_line", "\n-- pgairlock:no-transaction\nSELECT 1;", true, true},
		{"later_line_conflict", "\n-- pgairlock:no-transaction\nSELECT 1;", false, true},
		{"crlf", "-- pgairlock:no-transaction\r\nSELECT 1;", false, false},
		{"whitespace", "  -- pgairlock:no-transaction  \nSELECT 1;", false, false},
	} {
		for _, kind := range []string{"V", "U"} {
			t.Run(tc.name+"/"+kind, func(t *testing.T) {
				files := []store.File{{Kind: kind, Name: kind + "1__test.sql", Body: []byte(tc.sql), Transactional: tc.transactional}}
				if kind == "U" {
					files = append(files, store.File{Kind: "V", Name: "V1__test.sql", Body: []byte("SELECT 1;"), Transactional: true})
				}
				if err := validFiles(files); err != nil {
					t.Fatal(err)
				}
				if files[0].Transactional != tc.want {
					t.Fatalf("transactional = %v; want %v", files[0].Transactional, tc.want)
				}
			})
		}
	}
}
