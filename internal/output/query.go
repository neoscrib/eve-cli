package output

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/itchyny/gojq"
	"github.com/neoscrib/eve-cli/internal/esi"
)

// Query has no module, environment, file, shell, network, or additional-input access.
type Query struct{ code *gojq.Code }

func CompileQuery(source string) (*Query, error) {
	query, e := gojq.Parse(source)
	if e != nil {
		return nil, fmt.Errorf("invalid --jq expression: %w", e)
	}
	code, e := gojq.Compile(query, gojq.WithEnvironLoader(func() []string { return nil }))
	if e != nil {
		return nil, fmt.Errorf("cannot compile --jq expression: %w", e)
	}
	return &Query{code}, nil
}

// Apply buffers all results so query errors never emit partial output. A single
// result keeps its shape, multiple results become an array, and no results is [].
func (q *Query) Apply(ctx context.Context, b []byte, timeout time.Duration) ([]byte, error) {
	if len(b) == 0 {
		b = []byte("null")
	}
	v, e := esi.Decode(b)
	if e != nil {
		return nil, fmt.Errorf("--jq requires a JSON response")
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	iterator := q.code.RunWithContext(ctx, v)
	results := []json.RawMessage{}
	size := 0
	for {
		value, ok := iterator.Next()
		if !ok {
			break
		}
		if ctx.Err() != nil {
			return nil, fmt.Errorf("jq query cancelled or timed out: %w", ctx.Err())
		}
		if _, ok := value.(error); ok {
			return nil, fmt.Errorf("jq evaluation failed; check the expression against the response shape")
		}
		if len(results) >= 10000 {
			return nil, fmt.Errorf("jq query exceeds 10000 results; collect or limit results in the expression")
		}
		encoded, e := json.Marshal(value)
		if e != nil {
			return nil, fmt.Errorf("jq result is not representable as JSON")
		}
		size += len(encoded) + 1
		if size > 64<<20 {
			return nil, fmt.Errorf("jq output exceeds 64 MiB")
		}
		results = append(results, encoded)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if len(results) == 1 {
		return results[0], nil
	}
	return json.Marshal(results)
}
