package engineadapter

import (
	"testing"

	"github.com/pgairlock/pgairlock/internal/app"
	"github.com/pgairlock/pgairlock/pkg/engine/rehearse"
)

// The adapter reports the rehearsal engine's version, so `serve` runs the
// engine-upgrade sweep (P-AC26) with the real engine.
func TestEngineReportsItsVersion(t *testing.T) {
	var e app.Engine = New(Config{})
	v, ok := e.(app.VersionedEngine)
	if !ok {
		t.Fatal("engineadapter.Engine does not implement app.VersionedEngine: serve would skip the upgrade sweep")
	}
	if got := v.EngineVersion(); got == "" || got != rehearse.EngineVersion {
		t.Fatalf("EngineVersion() = %q, want %q", got, rehearse.EngineVersion)
	}
}
