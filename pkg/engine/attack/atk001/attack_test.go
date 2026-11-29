package atk001

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

func TestReferences(t *testing.T) {
	for _, tt := range []struct {
		name, sql, table string
		want             bool
	}{
		{"unqualified", "SELECT id FROM customers", "public.customers", true},
		{"qualified", "SELECT id FROM public.customers", "public.customers", true},
		{"quoted", `SELECT id FROM "public"."customers"`, "public.customers", true},
		{"case insensitive", "SELECT id FROM CUSTOMERS", "public.customers", true},
		{"bare table", "SELECT id FROM customers", "customers", true},
		{"unrelated", "SELECT id FROM orders", "public.customers", false},
		{"customer interactions", "SELECT id FROM customer_interactions", "public.customers", false},
		{"suffix boundary", "SELECT id FROM customers_archive", "public.customers", false},
		{"prefix boundary", "SELECT id FROM old_customers", "public.customers", false},
		{"empty query", "", "public.customers", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := references(tt.sql, tt.table); got != tt.want {
				t.Fatalf("references(%q, %q) = %v, want %v", tt.sql, tt.table, got, tt.want)
			}
		})
	}
}

func TestSelectQueries(t *testing.T) {
	queries := []attack.Query{
		{ID: "q001", SQL: "SELECT id, name FROM customers"},
		{ID: "q002", SQL: "SELECT id FROM customer_interactions"},
		{ID: "q003", SQL: "SELECT c.id FROM customers c JOIN orders o ON o.customer_id = c.id"},
		{ID: "q004", SQL: "SELECT id FROM orders"},
	}
	env := attack.Env{
		Plan: plan.Plan{Statements: []plan.Statement{
			{Subjects: []string{"public.customers"}},
			{Subjects: []string{"public.orders", "public.customers"}},
		}},
		OldQueries: queries,
	}
	want := []attack.Query{queries[0], queries[2], queries[3]}
	if got := selectQueries(env); !reflect.DeepEqual(got, want) {
		t.Fatalf("selected queries = %#v, want %#v (catalog order, each once)", got, want)
	}
	wantParams := proof.AttackParams{"query_ids": []any{"q001", "q003", "q004"}}
	if got := (atk{}).Params(env, ""); !reflect.DeepEqual(got, wantParams) {
		t.Fatalf("params = %#v, want %#v", got, wantParams)
	}
}

func TestRunNoMatchingQueries(t *testing.T) {
	for _, tt := range []struct {
		name     string
		subjects []string
		queries  []attack.Query
	}{
		{"empty catalog", []string{"public.customers"}, nil},
		{"unrelated catalog", []string{"public.customers"}, []attack.Query{{ID: "q002", SQL: "SELECT id FROM customer_interactions"}}},
		{"identifier suffix", []string{"public.customers"}, []attack.Query{{ID: "q005", SQL: "SELECT id FROM customers_archive"}}},
		{"no touched tables", nil, []attack.Query{{ID: "q001", SQL: "SELECT id FROM customers"}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			env := attack.Env{
				Plan:       plan.Plan{Statements: []plan.Statement{{Subjects: tt.subjects}}},
				OldQueries: tt.queries,
				NewClone: func(context.Context, string) (*pgx.ConnConfig, func() error, error) {
					t.Fatal("NewClone called without a matching previous-version query")
					return nil, nil, nil
				},
			}
			got := (atk{}).Run(context.Background(), env, "")
			if got.Status != proof.AttackInconclusive {
				t.Fatalf("status = %q, want inconclusive", got.Status)
			}
			if got.ID != ID || got.Origin != proof.OriginCatalog || got.Invariant != Invariant {
				t.Errorf("incorrect attack identity: %#v", got)
			}
			if !strings.Contains(got.Report, "reference a touched table, got none") {
				t.Errorf("report does not explain missing matching queries: %q", got.Report)
			}
			if len(got.Evidence) != 0 {
				t.Errorf("unexecuted attack has evidence: %v", got.Evidence)
			}
			wantParams := proof.AttackParams{"query_ids": []any{}}
			if !reflect.DeepEqual(got.Params, wantParams) {
				t.Errorf("params = %#v, want %#v", got.Params, wantParams)
			}
		})
	}
}
