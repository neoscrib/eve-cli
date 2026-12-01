package cli

import (
	"bytes"
	"github.com/neoscrib/eve-cli/internal/esi"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestAPIQueryRunsBeforeLookupAndFormatting(t *testing.T) {
	isolateConfig(t)
	lookups := 0
	d := dependencies{client: func(time.Duration) *esi.Client {
		c := esi.New(time.Second)
		c.HTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			body := `[{"type_id":34,"quantity":2},{"type_id":35,"quantity":1}]`
			if r.URL.Path == "/universe/names" {
				lookups++
				b, _ := io.ReadAll(r.Body)
				if string(b) != "[34]" {
					t.Fatal("lookup happened before filtering", string(b))
				}
				body = `[{"id":34,"name":"Tritanium","category":"inventory_type"}]`
			}
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})
		return c
	}}
	var out, diagnostics bytes.Buffer
	c, e := newCommand(&out, &diagnostics, d)
	if e != nil {
		t.Fatal(e)
	}
	c.SetArgs([]string{"api", "get", "/markets/10000002/orders", "order_type=sell", "--jq", "map(select(.quantity > 1) | {type_id, quantity})", "--output", "md"})
	if e = c.Execute(); e != nil {
		t.Fatal(e)
	}
	if lookups != 1 || !strings.Contains(out.String(), "Tritanium (34)") || strings.Contains(out.String(), "35") {
		t.Fatal(out.String())
	}
}
func TestAgentQueryReceivesStructuredReport(t *testing.T) {
	d, _ := agentFixture(t)
	out, _, e := runAgentCommand(t, d, "agents", "--jq", "[.results[] | {Name: .agent.agent_name, Level: .agent.level}]", "--output", "md")
	if e != nil || !strings.Contains(out, "Synthetic Agent") || !strings.Contains(out, "Name") || strings.Contains(out, "Corporation") {
		t.Fatal(out, e)
	}
}
func TestQueryValidationBeforeRequestsAndNoPartialOutput(t *testing.T) {
	isolateConfig(t)
	for _, args := range [][]string{{"api", "get", "/status", "--jq", ".["}, {"api", "get", "/status", "--jq", ".", "--output", "raw"}, {"api", "get", "/status", "--jq", ".", "--jq-timeout", "0s"}} {
		out, _, e := execute(t, args...)
		if e == nil || out != "" {
			t.Fatal(out, e)
		}
	}
	out, _, e := execute(t, "version", "--jq", `.,error("bad")`)
	if e == nil || out != "" {
		t.Fatal(out, e)
	}
}
func TestQueryRunsAfterAllPages(t *testing.T) {
	isolateConfig(t)
	d := dependencies{client: func(time.Duration) *esi.Client {
		c := esi.New(time.Second)
		c.HTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Header: http.Header{"X-Pages": {"2"}}, Body: io.NopCloser(strings.NewReader(`[{"quantity":2}]`)), Request: r}, nil
		})
		return c
	}}
	var out bytes.Buffer
	c, _ := newCommand(&out, &out, d)
	c.SetArgs([]string{"api", "get", "/markets/10000002/orders", "order_type=sell", "--all-pages", "--jq", "map(.quantity) | add", "--compact"})
	if e := c.Execute(); e != nil || out.String() != "4\n" {
		t.Fatal(out.String(), e)
	}
}
