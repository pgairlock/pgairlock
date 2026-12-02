//go:build integration

package rehearse_test

import (
	"slices"
	"testing"

	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// The golden template's existing foreign key customer_interactions.customer_id -> customers.
const fkExisting = "customer_interactions_customer_id_fkey"

// atk005aOn returns the ATK-005a instance whose invariant names table.
func atk005aOn(p proof.Proof, table string) proof.Attack {
	for _, a := range p.Attacks {
		if a.ID == "ATK-005a" && a.Invariant == "read_stall_budget."+table {
			return a
		}
	}
	return proof.Attack{}
}

// #248: rehearsal knows the template's existing constraints, so DROP
// CONSTRAINT of an existing foreign key is modelled, not unknown: it takes
// ACCESS EXCLUSIVE on both tables (PG 17), both are subjects, and ATK-005a
// stages a long reader on the referenced table. Without lock_timeout the
// DROP queues behind the reader and reads of the referenced table queue
// behind the DROP (broke); with lock_timeout it gives up instead (held).
func TestRehearse_DropExistingForeignKeyConvoysOnTheReferencedTable(t *testing.T) {
	recreate := "ALTER TABLE customer_interactions DROP CONSTRAINT " + fkExisting + ";\n" +
		"ALTER TABLE customer_interactions ADD CONSTRAINT ci_customer_fk FOREIGN KEY (customer_id) REFERENCES customers (id) NOT VALID;\n"

	bad := rehearseFile(t, golden.TestOptions, "V2__fk_recreate.sql", recreate)
	st := bad.Change.Statements[0]
	if st.Operation != "drop_constraint" || !slices.Contains(st.Subjects, fkReferencing) || !slices.Contains(st.Subjects, fkReferenced) {
		t.Fatalf("DROP CONSTRAINT of the existing foreign key: operation %q subjects %v, want drop_constraint on %s and %s",
			st.Operation, st.Subjects, fkReferencing, fkReferenced)
	}
	if a := atk005aOn(bad, fkReferenced); a.Status != proof.AttackBroke {
		t.Fatalf("ATK-005a on %s: %+v, want broke (no lock_timeout)", fkReferenced, a)
	}

	good := rehearseFile(t, golden.TestOptions, "V2__fk_recreate_timeout.sql", "SET lock_timeout = '50ms';\n"+recreate)
	if a := atk005aOn(good, fkReferenced); a.Status != proof.AttackHeld {
		t.Fatalf("ATK-005a on %s: %+v, want held (lock_timeout)", fkReferenced, a)
	}
}
