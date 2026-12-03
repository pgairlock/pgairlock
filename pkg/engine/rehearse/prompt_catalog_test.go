package rehearse

import (
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	"github.com/pgairlock/pgairlock/pkg/llm"
)

// The adversary prompt names every catalog attack that takes hold_ms, with
// when to choose it: a prompt that omits a required attack makes the model
// leave it out of runs and rejected, and the guard re-requests the round.
func TestAdversaryPrompt_NamesEveryAttackWithHoldMS(t *testing.T) {
	p, err := llm.Prompt("adversary")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range attack.All() {
		if _, ok := a.Params(attack.Env{}, "public.t")["hold_ms"]; !ok {
			continue
		}
		if !strings.Contains(p, "`"+a.ID()+"`, larger `hold_ms`") {
			t.Errorf("adversary prompt does not describe %s and its hold_ms", a.ID())
		}
	}
}
