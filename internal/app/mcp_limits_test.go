package app

import (
	"errors"
	"testing"

	"github.com/pgairlock/pgairlock/internal/mcp"
	"github.com/pgairlock/pgairlock/internal/policy"
)

func TestMCPErr_RunLimitsSayWhatToDoNext(t *testing.T) {
	for _, code := range []string{policy.CodeRunConcurrencyLimit, policy.CodeRunHourlyLimit} {
		var me *mcp.Error
		if !errors.As(mcpErr(policy.Refuse(code)), &me) || me.Code != code || me.NextAction == "" {
			t.Errorf("%s: %+v", code, me)
		}
	}
}
