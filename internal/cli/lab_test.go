package cli

import "testing"

func TestLabInitDefaults(t *testing.T) {
	cmd, _, err := labCommand(&Deps{}).Find([]string{"init"})
	if err != nil {
		t.Fatal(err)
	}
	for flag, minimum := range map[string]int{"rows": 2_000_000, "customers": 50_000} {
		got, err := cmd.Flags().GetInt(flag)
		if err != nil || got < minimum {
			t.Errorf("default %s = %d (%v), want at least %d", flag, got, err, minimum)
		}
	}
	force, err := cmd.Flags().GetBool("force")
	if err != nil || force {
		t.Fatalf("default force = %v (%v), want false", force, err)
	}
}
