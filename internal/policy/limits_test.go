package policy

import "testing"

func TestCheckRunLimits(t *testing.T) {
	l := RunLimits{Concurrent: 1, PerHour: 3}
	for _, tc := range []struct {
		running, lastHour int
		want              string
	}{
		{0, 0, ""},
		{0, 2, ""},
		{1, 0, CodeRunConcurrencyLimit},
		{1, 3, CodeRunConcurrencyLimit}, // concurrency is reported first
		{0, 3, CodeRunHourlyLimit},
	} {
		if got := code(CheckRunLimits(tc.running, tc.lastHour, l)); got != tc.want {
			t.Errorf("running=%d lastHour=%d: %q, want %q", tc.running, tc.lastHour, got, tc.want)
		}
	}
	if DefaultRunLimits.Concurrent != 1 || DefaultRunLimits.PerHour != 20 {
		t.Fatalf("defaults %+v", DefaultRunLimits)
	}
	if Refuse(CodeRunConcurrencyLimit).HTTP != 429 || Refuse(CodeRunHourlyLimit).HTTP != 429 {
		t.Fatal("run limits answer 429")
	}
}
