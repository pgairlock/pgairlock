package golden

import "testing"

func TestCheckLabHost(t *testing.T) {
	for _, h := range []string{"127.0.0.1", "localhost", "::1"} {
		if err := CheckLabHost(h); err != nil {
			t.Errorf("%s: %v", h, err)
		}
	}
	for _, h := range []string{"10.0.0.5", "db.example.com", ""} {
		if err := CheckLabHost(h); err == nil {
			t.Errorf("%s: accepted a non-loopback host", h)
		}
	}
}
