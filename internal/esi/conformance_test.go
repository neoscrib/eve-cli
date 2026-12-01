package esi

import (
	"github.com/neoscrib/eve-cli/internal/spec"
	"testing"
)

func TestEveryOperationDispatchesOrReportsValidation(t *testing.T) {
	r := registry(t)
	for _, op := range r.Operations {
		t.Run(op.ID, func(t *testing.T) {
			req, e := Build(r, op, nil, nil, nil, spec.CompatibilityDate)
			if e != nil {
				if e.Error() == "" {
					t.Fatal("empty validation error")
				}
				return
			}
			if req.Method != op.Method || req.URL == "" {
				t.Fatal("invalid dispatch")
			}
		})
	}
}
