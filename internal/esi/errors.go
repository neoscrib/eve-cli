package esi

import "fmt"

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
