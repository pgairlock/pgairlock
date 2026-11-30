package rehearse

import (
	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	"github.com/pgairlock/pgairlock/pkg/engine/lint"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// RegistryInputs identifies the whole catalog: every lint rule (Rules) and
// every attack template (AttackRegistry), including those not selected for
// this migration. Legacy attacks are version 1; versioned templates may
// implement Version() string when their behavior changes.
func RegistryInputs() proof.Manifest {
	m := proof.Manifest{EngineVersion: EngineVersion}
	for _, r := range lint.Rules() {
		m.Rules = append(m.Rules, proof.ComponentRef{ID: r.ID(), Version: r.Version()})
	}
	for _, a := range attack.All() {
		v := "1"
		if versioned, ok := a.(interface{ Version() string }); ok {
			v = versioned.Version()
		}
		m.AttackRegistry = append(m.AttackRegistry, proof.ComponentRef{ID: a.ID(), Version: v})
	}
	return m
}
