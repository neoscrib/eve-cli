package cli

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/neoscrib/eve-cli/internal/esi"
)

func TestPaginationRateCooldownHasNoPartialOutput(t *testing.T) {
	isolateConfig(t)
	calls := 0
	d := dependencies{client: func(time.Duration) *esi.Client {
		c := esi.New(time.Second)
		c.HTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			return &http.Response{
				StatusCode: 200,
				Header: http.Header{
					"X-Pages": {"2"}, "X-Ratelimit-Group": {"market"},
					"X-Ratelimit-Remaining": {"0"}, "X-Ratelimit-Limit": {"150/15m"},
				},
				Body: io.NopCloser(strings.NewReader(`[{"order_id":1}]`)), Request: r,
			}, nil
		})
		return c
	}}
	var out, diagnostics bytes.Buffer
	root, err := newCommand(&out, &diagnostics, d)
	if err != nil {
		t.Fatal(err)
	}
	root.SetArgs([]string{"market", "orders", "region_id=10000002", "order_type=sell", "--all-pages"})
	err = root.Execute()
	if ExitCode(err) != 7 || out.Len() != 0 || calls != 1 || !strings.Contains(err.Error(), "retry after") || !strings.Contains(err.Error(), "page 2") {
		t.Fatal("cooldown bypassed, partial data emitted, or exit code changed", err, out.String(), calls)
	}
}
