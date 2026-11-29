package llm

import (
	"fmt"
	"net/http"
	"strconv"
	"time"
)

// HTTPError is the StatusError adapters return for provider HTTP errors.
type HTTPError struct {
	Provider string
	Status   int
	After    time.Duration
	Err      error
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("llm: %s: HTTP %d: %v", e.Provider, e.Status, e.Err)
}
func (e *HTTPError) Unwrap() error             { return e.Err }
func (e *HTTPError) HTTPStatus() int           { return e.Status }
func (e *HTTPError) RetryAfter() time.Duration { return e.After }

// RetryAfter parses a Retry-After header (seconds or HTTP date); 0 if absent.
func RetryAfter(h http.Header) time.Duration {
	v := h.Get("Retry-After")
	if v == "" {
		return 0
	}
	if s, err := strconv.Atoi(v); err == nil && s >= 0 {
		return time.Duration(s) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}
