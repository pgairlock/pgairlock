package cli

import (
	"bytes"
	"context"
	"testing"
)

func TestVersionFlagMatchesVersionCommand(t *testing.T) {
	for _, args := range [][]string{{"version"}, {"--version"}} {
		var out, errb bytes.Buffer
		code := Run(context.Background(), args, Deps{Stdout: &out, Stderr: &errb, Version: "1.2.3"})
		if code != 0 || out.String() != "pgairlock 1.2.3\n" {
			t.Fatalf("%v: code=%d stdout=%q stderr=%q", args, code, out.String(), errb.String())
		}
	}
}
