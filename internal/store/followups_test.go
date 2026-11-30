//go:build integration

package store

import (
	"github.com/pgairlock/pgairlock/internal/policy"
	"github.com/pgairlock/pgairlock/pkg/proof"
	"testing"
)

func TestRegistryUpgradeSameEngine(t *testing.T) {
	for _, kind := range []string{"rule", "attack"} {
		t.Run(kind, func(t *testing.T) {
			f := newFx(t)
			if _, err := f.s.SweepEngineUpgrade(f.ctx, "0.1.0"); err != nil {
				t.Fatal(err)
			}
			c, p := f.rehearsed(t, userActor(f.D), proof.VerdictGreen)
			if _, err := f.s.Decide(f.ctx, userActor(f.B), approveReq(c, p, f.envA)); err != nil {
				t.Fatal(err)
			}
			f.s.opts.EngineOverlay = func(m *proof.Manifest) {
				if kind == "rule" {
					m.Rules = []proof.ComponentRef{{ID: "PGA001", Version: "2"}}
				} else {
					m.Attacks = []proof.ComponentRef{{ID: "ATK-003", Version: "2"}}
				}
			}
			if n, err := f.s.SweepEngineUpgrade(f.ctx, "0.1.0"); err != nil || n != 1 {
				t.Fatalf("registry upgrade: %d %v", n, err)
			}
			if f.status(t, c.ID) != policy.Stale {
				t.Fatal("registry change kept approval live")
			}
			if n, err := f.s.SweepEngineUpgrade(f.ctx, "0.1.0"); err != nil || n != 0 {
				t.Fatalf("repeat: %d %v", n, err)
			}
		})
	}
}
