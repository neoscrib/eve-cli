package cli

import (
	"context"
	"errors"
	"github.com/neoscrib/eve-cli/internal/esi"
)

type Failure struct {
	Code int
	Err  error
}

func (e *Failure) Error() string { return e.Err.Error() }
func (e *Failure) Unwrap() error { return e.Err }

// ExitCode is stable for automation: 2 usage, 3 credentials, 4 scopes,
// 5 transport/cancellation, 6 API, 7 pagination. Code 1 is reserved.
func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	var f *Failure
	if errors.As(err, &f) {
		return f.Code
	}
	var api *esi.APIError
	var limit *esi.RateLimitError
	if errors.As(err, &limit) {
		return 6
	}
	if errors.As(err, &api) {
		if api.Status == 401 {
			return 3
		}
		if api.Status == 403 {
			return 4
		}
		return 6
	}
	var transport *esi.TransportError
	if errors.As(err, &transport) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return 5
	}
	return 2
}
