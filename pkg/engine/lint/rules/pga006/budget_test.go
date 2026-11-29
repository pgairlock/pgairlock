package pga006_test

import (
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/lint/rules/pga006"
	"github.com/pgairlock/pgairlock/pkg/engine/rehearse"
)

// A blocking statement waits up to lock_timeout, and every reader or writer
// queued behind it waits as long (ATK-005a). The suggested lock_timeout must
// therefore be below the default stall budget, or following the fix breaks
// the budget it is meant to protect.
func TestFixTimeoutBelowDefaultBudget(t *testing.T) {
	m := regexp.MustCompile(`lock_timeout = '(\d+)ms'`).FindStringSubmatch(pga006.Fix)
	if m == nil {
		t.Fatalf("fix does not suggest a lock_timeout in ms: %q", pga006.Fix)
	}
	ms, _ := strconv.Atoi(m[1])
	if int64(ms) >= rehearse.DefaultBudgetMS {
		t.Errorf("suggested lock_timeout %d ms is not below the default stall budget %d ms", ms, rehearse.DefaultBudgetMS)
	}
	if pga006.DefaultBudgetMS != rehearse.DefaultBudgetMS {
		t.Errorf("pga006.DefaultBudgetMS %d, rehearse.DefaultBudgetMS %d", pga006.DefaultBudgetMS, rehearse.DefaultBudgetMS)
	}
	if !strings.Contains(pga006.Fix, strconv.Itoa(rehearse.DefaultBudgetMS)+" ms") || !strings.Contains(pga006.Fix, "55P03") {
		t.Errorf("fix should name the default budget and the retry SQLSTATE: %q", pga006.Fix)
	}
}
