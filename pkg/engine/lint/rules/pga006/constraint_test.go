package pga006

import "testing"

// Locks measured on the lab (PostgreSQL 17): ADD FOREIGN KEY takes SHARE ROW
// EXCLUSIVE on both tables (blocks writes; queued writers wait behind it),
// ADD CONSTRAINT … UNIQUE [USING INDEX] ACCESS EXCLUSIVE, VALIDATE CONSTRAINT
// only SHARE UPDATE EXCLUSIVE (blocks neither reads nor writes).
func TestConstraintLocks(t *testing.T) {
	for sql, want := range map[string]int{
		"ALTER TABLE orders ADD CONSTRAINT f FOREIGN KEY (customer_id) REFERENCES customers(id);":                                                                                                        1,
		"ALTER TABLE orders ADD CONSTRAINT f FOREIGN KEY (customer_id) REFERENCES customers(id) NOT VALID;":                                                                                              1,
		"ALTER TABLE orders ADD CONSTRAINT u UNIQUE USING INDEX orders_code_idx;":                                                                                                                        1,
		"ALTER TABLE orders ADD CONSTRAINT u UNIQUE (code);":                                                                                                                                             1,
		"SET lock_timeout = '100ms';\nALTER TABLE orders ADD CONSTRAINT f FOREIGN KEY (customer_id) REFERENCES customers(id) NOT VALID;":                                                                 0,
		"ALTER TABLE orders ADD CONSTRAINT f FOREIGN KEY (customer_id) REFERENCES customers(id) NOT VALID;\nSET lock_timeout = '100ms';\nALTER TABLE orders VALIDATE CONSTRAINT f;":                      1,
		"SET lock_timeout = '100ms';\nALTER TABLE orders ADD CONSTRAINT f FOREIGN KEY (customer_id) REFERENCES customers(id) NOT VALID;\nRESET lock_timeout;\nALTER TABLE orders VALIDATE CONSTRAINT f;": 0,
	} {
		if f := check(sql); len(f) != want {
			t.Errorf("%q: want %d findings, got %+v", sql, want, f)
		}
	}
}
