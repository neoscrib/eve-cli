package esi

import (
	"fmt"
	"time"
)

// RateLimitError means a known cooldown prevented a network request. No HTTP
// status is invented for a request that was never sent.
type RateLimitError struct{ RetryAfter time.Duration }

func (e *RateLimitError) Error() string {
	return fmt.Sprintf("ESI rate limit cooldown (retry after %s)", roundedDelay(e.RetryAfter))
}

type APIError struct {
	Method     string
	Status     int
	RetryAfter string
}

func (e *APIError) Error() string {
	if e.RetryAfter != "" {
		return fmt.Sprintf("ESI %s returned HTTP %d (retry after %s)", e.Method, e.Status, e.RetryAfter)
	}
	return fmt.Sprintf("ESI %s returned HTTP %d", e.Method, e.Status)
}

type TransportError struct{ Message string }

func (e *TransportError) Error() string { return e.Message }
