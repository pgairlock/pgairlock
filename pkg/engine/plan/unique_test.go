package plan

import (
	"strings"
	"testing"
)

// ADD CONSTRAINT … UNIQUE / PRIMARY KEY takes ACCESS EXCLUSIVE on the table
// (measured on the lab, PostgreSQL 17): without USING INDEX it also builds the
// index under that lock; with USING INDEX it only attaches an existing one.
func TestPlan_AddUniqueConstraint(t *testing.T) {
	const req = "read_stall_budget,write_stall_budget,ATK-005a,ATK-006,rows_preserved,data_preserved"
	for sql, op := range map[string]Operation{
		"ALTER TABLE public.orders ADD CONSTRAINT orders_code_key UNIQUE (code)":                      AddUniqueOp,
		"ALTER TABLE public.orders ADD CONSTRAINT orders_pkey PRIMARY KEY (id)":                       AddUniqueOp,
		"ALTER TABLE ONLY public.orders ADD UNIQUE (code)":                                            AddUniqueOp,
		"ALTER TABLE public.orders ADD CONSTRAINT orders_code_key UNIQUE USING INDEX orders_code_idx": AddUniqueUsingIndexOp,
		"ALTER TABLE public.orders ADD CONSTRAINT orders_pkey PRIMARY KEY USING INDEX orders_id_idx":  AddUniqueUsingIndexOp,
	} {
		s := build(sql).Statements[0]
		if s.Unknown || s.Operation != op || s.Lock != LockAccessExclusive ||
			strings.Join(s.Subjects, ",") != "public.orders" || strings.Join(s.Requires, ",") != req {
			t.Errorf("%s: unknown=%v op=%s lock=%q subjects=%v requires=%v", sql, s.Unknown, s.Operation, s.Lock, s.Subjects, s.Requires)
		}
	}
	// A unique constraint added earlier is known to a later DROP CONSTRAINT.
	p := build("ALTER TABLE public.orders ADD CONSTRAINT u UNIQUE (code);\nALTER TABLE public.orders DROP CONSTRAINT u;")
	if s := p.Statements[1]; s.Unknown || s.Operation != DropConstraintOp {
		t.Errorf("drop of a unique added earlier: unknown=%v op=%s", s.Unknown, s.Operation)
	}
}
