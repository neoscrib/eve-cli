package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/neoscrib/eve-cli/internal/esi"
	"github.com/spf13/cobra"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestPagination(t *testing.T) {
	for _, tt := range []struct {
		name         string
		max          int
		fail, object bool
		wantErr      bool
	}{{"success", 3, false, false, false}, {"bound", 1, false, false, true}, {"partial failure", 3, true, false, true}, {"shape mismatch", 3, false, true, true}} {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			cmd := &cobra.Command{}
			cmd.SetOut(&out)
			cmd.SetContext(context.Background())
			c := esi.New(time.Second)
			c.HTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Query().Get("page") != "2" {
					t.Fatal(r.URL)
				}
				status := 200
				body := `[{"id":9223372036854775807}]`
				if tt.fail {
					status = 400
				}
				if tt.object {
					body = `{}`
				}
				return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})
			first := esi.Response{Status: 200, Header: http.Header{"X-Pages": {"2"}}, Body: []byte(`[{"id":1}]`)}
			req := esi.Request{Method: "GET", URL: "https://esi.evetech.net/test?page=1", Header: http.Header{}}
			e := paginate(cmd, c, req, first, &options{maxPages: tt.max, format: "json"})
			if (e != nil) != tt.wantErr {
				t.Fatal(e)
			}
			if tt.wantErr {
				if out.Len() != 0 {
					t.Fatal("partial output", out.String())
				}
				return
			}
			var result []map[string]json.Number
			if e := json.Unmarshal(out.Bytes(), &result); e != nil || len(result) != 2 || result[1]["id"] != "9223372036854775807" {
				t.Fatalf("%s %v", out.String(), e)
			}
		})
	}
}
func TestExitCodes(t *testing.T) {
	for _, tt := range []struct {
		err  error
		want int
	}{{nil, 0}, {fmt.Errorf("usage"), 2}, {&Failure{Code: 3, Err: fmt.Errorf("login")}, 3}, {&esi.APIError{Status: 403}, 4}, {&esi.TransportError{Message: "failed"}, 5}, {&esi.APIError{Status: 500}, 6}, {fmt.Errorf("operation: %w", &esi.RateLimitError{RetryAfter: 2 * time.Minute}), 6}, {&Failure{Code: 7, Err: fmt.Errorf("page")}, 7}} {
		if got := ExitCode(tt.err); got != tt.want {
			t.Errorf("got %d want %d", got, tt.want)
		}
	}
}
