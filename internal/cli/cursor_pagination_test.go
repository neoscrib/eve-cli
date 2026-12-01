package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/neoscrib/eve-cli/internal/auth"
	"github.com/neoscrib/eve-cli/internal/esi"
	"github.com/neoscrib/eve-cli/internal/spec"
	"github.com/spf13/cobra"
	"golang.org/x/oauth2"
)

func TestCursorTraversalDirectionDeduplicationAndOpaquePositions(t *testing.T) {
	for _, direction := range []string{"before", "after"} {
		t.Run(direction, func(t *testing.T) {
			var out bytes.Buffer
			cmd := &cobra.Command{}
			cmd.SetOut(&out)
			cmd.SetContext(context.Background())
			firstPosition := "a+/=&?https://other.example/"
			secondPosition := "b+/=&?"
			firstBody := `{"records":[{"id":9223372036854775807,"version":"first"},{"id":2}],"cursor":{"` + direction + `":"` + firstPosition + `"}}`
			secondBody := `{"records":[{"id":9223372036854775807,"version":"second"},{"id":1}],"cursor":{"` + direction + `":"` + secondPosition + `"}}`
			calls := 0
			client := esi.New(time.Second)
			client.HTTP.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				wantPosition := firstPosition
				body := secondBody
				if calls == 1 {
					wantPosition = secondPosition
					body = `{"records":[]}`
				}
				calls++
				if calls > 2 || req.URL.Host != "esi.evetech.net" || req.URL.Path != "/test" || req.URL.Query().Get(direction) != wantPosition || req.URL.Query().Get("limit") != "50" || req.URL.Query().Get("state") != "Active" || req.Header.Get("Authorization") != "Bearer synthetic-token" {
					t.Fatal("cursor was decoded, filters changed, or credentials left the original host")
				}
				other := "before"
				if direction == "before" {
					other = "after"
				}
				if req.URL.Query().Has(other) {
					t.Fatal("opposite traversal direction was retained")
				}
				return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
			})
			start := "https://esi.evetech.net/test?limit=50&state=Active"
			if direction == "after" {
				start += "&after=0"
			}
			req := esi.Request{Method: "GET", URL: start, Header: http.Header{"Authorization": {"Bearer synthetic-token"}}}
			plan := paginationPlan{cursor: &spec.CursorPagination{RecordsField: "records", IDSchema: spec.Object{"type": "integer"}}, direction: direction}
			if err := paginateCursor(cmd, client, req, esi.Response{Body: []byte(firstBody)}, &options{maxPages: 3, format: "json", noCache: true}, &spec.Registry{}, plan); err != nil {
				t.Fatal(err)
			}
			var got []map[string]json.RawMessage
			if err := json.Unmarshal(out.Bytes(), &got); err != nil || len(got) != 3 || string(got[0]["id"]) != "9223372036854775807" || calls != 2 {
				t.Fatal("aggregation, ID precision, or termination failed", out.String(), err)
			}
			wantVersion := `"first"`
			if direction == "after" {
				wantVersion = `"second"`
			}
			if string(got[0]["version"]) != wantVersion {
				t.Fatal("wrong duplicate version retained", out.String())
			}
		})
	}
}

func TestCursorFailuresNeverEmitPartialOutput(t *testing.T) {
	first := `{"records":[{"id":1}],"cursor":{"before":"a"}}`
	for _, tt := range []struct {
		name, first, next string
		max, status       int
		cancel            bool
	}{
		{name: "page limit", first: first, max: 1},
		{name: "terminal probe bounded", first: first, next: `{"records":[{"id":2}],"cursor":{"before":"b"}}`, max: 2},
		{name: "repeated cursor", first: first, next: `{"records":[{"id":2}],"cursor":{"before":"a"}}`, max: 5},
		{name: "missing cursor", first: `{"records":[{"id":1}]}`, max: 5},
		{name: "invalid cursor", first: `{"records":[{"id":1}],"cursor":{"before":42}}`, max: 5},
		{name: "missing record id", first: first, next: `{"records":[{}],"cursor":{"before":"b"}}`, max: 5},
		{name: "invalid record id", first: first, next: `{"records":[{"id":true}],"cursor":{"before":"b"}}`, max: 5},
		{name: "scalar record", first: first, next: `{"records":[1],"cursor":{"before":"b"}}`, max: 5},
		{name: "wrong record field", first: first, next: `{"other":[],"cursor":{}}`, max: 5},
		{name: "null record field", first: first, next: `{"records":null}`, max: 5},
		{name: "changed envelope", first: first, next: `{"records":[],"metadata":{}}`, max: 5},
		{name: "invalid JSON", first: first, next: `{`, max: 5},
		{name: "late API failure", first: first, next: `{"error":"synthetic rejection"}`, max: 5, status: 403},
		{name: "cancellation", first: first, next: `{"records":[]}`, max: 5, cancel: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			cmd := &cobra.Command{}
			cmd.SetOut(&out)
			cmd.SetContext(ctx)
			calls := 0
			client := esi.New(time.Second)
			client.HTTP.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				if calls > 1 {
					t.Fatal("failure did not stop traversal")
				}
				if tt.cancel {
					cancel()
				}
				status := tt.status
				if status == 0 {
					status = 200
				}
				return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(tt.next)), Request: req}, nil
			})
			plan := paginationPlan{cursor: &spec.CursorPagination{RecordsField: "records", IDSchema: spec.Object{"type": "integer"}}, direction: "before"}
			err := paginateCursor(cmd, client, esi.Request{Method: "GET", URL: "https://esi.evetech.net/test", Header: http.Header{}}, esi.Response{Body: []byte(tt.first)}, &options{maxPages: tt.max, format: "json"}, &spec.Registry{}, plan)
			if err == nil || out.Len() != 0 {
				t.Fatal("failure emitted partial results", err, out.String())
			}
		})
	}
}

func TestCursorEmptyDatasetAndByteLimit(t *testing.T) {
	for _, oversized := range []bool{false, true} {
		var out bytes.Buffer
		cmd := &cobra.Command{}
		cmd.SetOut(&out)
		cmd.SetContext(context.Background())
		client := esi.New(time.Second)
		client.HTTP.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
			t.Fatal("terminal or oversized first page triggered HTTP")
			return nil, nil
		})
		body := []byte(`{"records":[]}`)
		if oversized {
			body = make([]byte, maxAggregateBytes+1)
		}
		plan := paginationPlan{cursor: &spec.CursorPagination{RecordsField: "records", IDSchema: spec.Object{"type": "integer"}}, direction: "before"}
		err := paginateCursor(cmd, client, esi.Request{Method: "GET", URL: "https://esi.evetech.net/test", Header: http.Header{}}, esi.Response{Body: body}, &options{maxPages: 1, format: "json"}, &spec.Registry{}, plan)
		if oversized {
			if err == nil || !strings.Contains(err.Error(), "64 MiB") || out.Len() != 0 {
				t.Fatal("byte bound was ignored", err)
			}
		} else if err != nil || out.String() != "[]\n" {
			t.Fatal("empty dataset changed shape", err, out.String())
		}
	}
}

func TestCursorCLIOutputAndValidation(t *testing.T) {
	isolateConfig(t)
	for _, format := range []string{"json", "jsonl", "table", "jq"} {
		t.Run(format, func(t *testing.T) {
			calls := 0
			d := dependencies{client: func(time.Duration) *esi.Client {
				client := esi.New(time.Second)
				client.HTTP.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
					calls++
					if req.Header.Get("Authorization") != "" || req.URL.Path != "/freelance-jobs" || req.URL.Query().Get("limit") != "10" {
						t.Fatal("public cursor request changed authentication or filters")
					}
					body := `{"freelance_jobs":[{"id":"00000000-0000-4000-8000-000000000001","name":"Synthetic Job"}],"cursor":{"before":"opaque+/="}}`
					if req.URL.Query().Has("before") {
						if req.URL.Query().Get("before") != "opaque+/=" {
							t.Fatal("opaque cursor was not preserved")
						}
						body = `{"freelance_jobs":[]}`
					}
					if calls > 3 {
						t.Fatal("empty cursor page did not terminate")
					}
					return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
				})
				return client
			}}
			var out, diagnostics bytes.Buffer
			root, err := newCommand(&out, &diagnostics, d)
			if err != nil {
				t.Fatal(err)
			}
			outputFormat := format
			if format == "jq" {
				outputFormat = "json"
			}
			args := []string{"api", "get", "/freelance-jobs", "limit=10", "--all-pages", "--max-pages", "2", "--output", outputFormat, "--resolve-ids=false"}
			want := "Synthetic Job"
			if format == "jq" {
				args = append(args, "--jq", "length", "--compact")
				want = "1\n"
			}
			root.SetArgs(args)
			if err := root.Execute(); err != nil || calls != 2 || diagnostics.Len() != 0 || !strings.Contains(out.String(), want) || strings.Contains(out.String(), "cursor") {
				t.Fatalf("%s: %v %s %s", format, err, out.String(), diagnostics.String())
			}
			if format == "json" && (!json.Valid(out.Bytes()) || out.Bytes()[0] != '[') {
				t.Fatal("aggregated cursor output is not an array", out.String())
			}
			if format == "jsonl" && (!json.Valid(bytes.TrimSpace(out.Bytes())) || out.Bytes()[0] != '{') {
				t.Fatal("JSONL output is not one record per line", out.String())
			}
			out.Reset()
			root, err = newCommand(&out, &diagnostics, d)
			if err != nil {
				t.Fatal(err)
			}
			root.SetArgs([]string{"api", "get", "/freelance-jobs", "limit=10", "--compact"})
			if err := root.Execute(); err != nil || calls != 3 || !json.Valid(out.Bytes()) || !strings.Contains(out.String(), `"cursor":{"before":"opaque+/="}`) {
				t.Fatal("single-page response envelope changed", err, out.String())
			}
		})
	}
	for _, args := range [][]string{
		{"api", "get", "/freelance-jobs", "before=a", "after=b"},
		{"api", "get", "/freelance-jobs", "query.before="},
		{"api", "get", "/freelance-jobs", "--page", "1"},
		{"api", "get", "/characters/12345678/wallet/transactions"},
	} {
		out, _, err := execute(t, append(args, "--all-pages", "--dry-run")...)
		if ExitCode(err) != 2 || out != "" {
			t.Fatalf("invalid cursor arguments accepted: %v: %v %s", args, err, out)
		}
	}
	// Cursor tokens remain opaque even in request previews.
	out, _, err := execute(t, "api", "get", "/freelance-jobs", "after=a+/=", "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	var req esi.Request
	if err := json.Unmarshal([]byte(out), &req); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(req.URL)
	if u.Query().Get("after") != "a+/=" {
		t.Fatal("single-page opaque cursor changed")
	}
}

func TestCursorShortcutAuthenticationAndPartialFailureExitCode(t *testing.T) {
	m, d := setupProfiles(t)
	r, err := spec.Bundled()
	if err != nil {
		t.Fatal(err)
	}
	op, _, err := r.Find("/characters/{character_id}/military-campaigns/objectives", "GET")
	if err != nil {
		t.Fatal(err)
	}
	expiry := time.Now().Add(time.Hour)
	scopes := op.Security[0]["OAuth2"]
	if err := m.SaveLogin(context.Background(), auth.Identity{ID: "12345678", Name: "Synthetic Pilot", Scopes: scopes, Expires: expiry}, "synthetic-client", &oauth2.Token{AccessToken: "fixture-cursor-access", RefreshToken: "fixture-refresh", Expiry: expiry}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	lateFailure := false
	d.client = func(time.Duration) *esi.Client {
		client := esi.New(time.Second)
		client.HTTP.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			if req.URL.Path != "/characters/12345678/military-campaigns/objectives" || req.Header.Get("Authorization") != "Bearer fixture-cursor-access" || req.URL.Query().Get("limit") != "10" {
				t.Fatal("cursor shortcut lost its selected character, credentials, or filters")
			}
			status := 200
			body := `{"objectives":[{"id":"00000000-0000-4000-8000-000000000001","campaign_id":"00000000-0000-4000-8000-000000000002","is_committed":true,"contributed":9223372036854775807,"last_modified":"2026-01-01T00:00:00Z"}],"cursor":{"before":"next"}}`
			if req.URL.Query().Get("before") == "next" {
				body = `{"objectives":[]}`
				if lateFailure {
					status = 403
					body = `{"error":"synthetic rejection"}`
				}
			}
			if status == 200 {
				response := op.Responses["200"].(map[string]any)
				media := response["content"].(map[string]any)["application/json"].(map[string]any)
				value, err := esi.Decode([]byte(body))
				if err != nil || esi.Validate(r, media["schema"].(map[string]any), value) != nil {
					t.Fatal("cursor fixture does not match the bundled schema", err)
				}
			}
			return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
		})
		return client
	}
	for _, failed := range []bool{false, true} {
		for _, entry := range [][]string{{"character", "military-campaigns", "objectives"}, {"api", "call", op.ID}} {
			calls = 0
			lateFailure = failed
			var out, diagnostics bytes.Buffer
			root, err := newCommand(&out, &diagnostics, d)
			if err != nil {
				t.Fatal(err)
			}
			root.SetArgs(append(append([]string{}, entry...), "limit=10", "--all-pages", "--max-pages", "2", "--jq", ".[0].contributed", "--compact"))
			err = root.Execute()
			if failed {
				if ExitCode(err) != 7 || out.Len() != 0 || calls != 2 {
					t.Fatal("late cursor failure changed exit code or emitted partial data", err, out.String(), calls)
				}
			} else if err != nil || calls != 2 || out.String() != "9223372036854775807\n" || diagnostics.Len() != 0 {
				t.Fatal("authenticated cursor traversal or precision failed", err, out.String(), calls)
			}
		}
	}
}
