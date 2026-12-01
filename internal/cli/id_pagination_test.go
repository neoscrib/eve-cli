package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/neoscrib/eve-cli/internal/auth"
	"github.com/neoscrib/eve-cli/internal/esi"
	"github.com/neoscrib/eve-cli/internal/spec"
	"github.com/spf13/cobra"
	"golang.org/x/oauth2"
)

func TestIDPaginationTraversal(t *testing.T) {
	for _, inclusive := range []bool{true, false} {
		name, field := "last_mail_id", "mail_id"
		bodies := []string{`[{"mail_id":9223372036854775807},{"mail_id":20}]`, `[{"mail_id":10}]`, `[]`}
		if inclusive {
			name, field = "from_id", "transaction_id"
			bodies = []string{`[{"transaction_id":9223372036854775807},{"transaction_id":20,"version":"first"}]`, `[{"transaction_id":20,"version":"second"},{"transaction_id":10}]`, `[{"transaction_id":10}]`}
		}
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			cmd := &cobra.Command{}
			cmd.SetOut(&out)
			cmd.SetContext(context.Background())
			calls := 0
			client := esi.New(time.Second)
			client.HTTP.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				want := []string{"20", "10"}[calls]
				calls++
				if req.URL.Host != "esi.evetech.net" || req.URL.Path != "/test" || req.URL.Query().Get(name) != want || req.URL.Query().Get("labels") != "1,2" || req.Header.Get("Authorization") != "Bearer synthetic-token" || req.Header.Get("X-Test") != "preserved" {
					t.Fatal("ID cursor, filters, host, or headers changed", req.URL)
				}
				return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(bodies[calls])), Request: req}, nil
			})
			paging := &spec.IDPagination{Parameter: name, IDField: field, Inclusive: inclusive, IDSchema: spec.Object{"type": "integer"}}
			err := paginateID(cmd, client, esi.Request{Method: "GET", URL: "https://esi.evetech.net/test?labels=1%2C2", Header: http.Header{"Authorization": {"Bearer synthetic-token"}, "X-Test": {"preserved"}}}, esi.Response{Body: []byte(bodies[0])}, &options{maxPages: 3, format: "json", noCache: true}, &spec.Registry{}, paging)
			var result []map[string]json.RawMessage
			if err != nil || json.Unmarshal(out.Bytes(), &result) != nil || len(result) != 3 || calls != 2 || string(result[0][field]) != "9223372036854775807" {
				t.Fatal("traversal or precision failed", err, out.String(), calls)
			}
			if inclusive && string(result[1]["version"]) != `"first"` {
				t.Fatal("boundary duplicate replaced earlier record", out.String())
			}
		})
	}
}

func TestIDPaginationLimitsAndMalformedPages(t *testing.T) {
	for _, tt := range []struct {
		name, first, next, start string
		max, status              int
		cancel, oversized        bool
		exclusive                bool
	}{
		{name: "page cap", first: `[{"transaction_id":20}]`, max: 1},
		{name: "terminal probe counts", first: `[{"transaction_id":20}]`, next: `[{"transaction_id":10}]`, max: 2},
		{name: "repeated boundary", first: `[{"transaction_id":20}]`, next: `[{"transaction_id":20},{"transaction_id":20}]`, max: 3},
		{name: "newer records", first: `[{"transaction_id":20}]`, next: `[{"transaction_id":21}]`, max: 3},
		{name: "exclusive boundary repeated", first: `[{"transaction_id":20}]`, next: `[{"transaction_id":20}]`, exclusive: true, max: 3},
		{name: "missing ID", first: `[{"transaction_id":20}]`, next: `[{}]`, max: 3},
		{name: "string ID", first: `[{"transaction_id":"20"}]`, max: 3},
		{name: "fractional ID", first: `[{"transaction_id":20.5}]`, max: 3},
		{name: "boolean ID", first: `[{"transaction_id":true}]`, max: 3},
		{name: "negative ID", first: `[{"transaction_id":-1}]`, max: 3},
		{name: "zero ID", first: `[{"transaction_id":0}]`, max: 3},
		{name: "overflow ID", first: `[{"transaction_id":9223372036854775808}]`, max: 3},
		{name: "nonobject record", first: `[1]`, max: 3},
		{name: "wrong shape", first: `[{"transaction_id":20}]`, next: `{}`, max: 3},
		{name: "null array", first: `null`, max: 3},
		{name: "invalid JSON", first: `[{"transaction_id":20}]`, next: `[`, max: 3},
		{name: "late failure", first: `[{"transaction_id":20}]`, next: `{"error":"synthetic rejection"}`, status: 403, max: 3},
		{name: "cancel", first: `[{"transaction_id":20}]`, next: `[]`, cancel: true, max: 3},
		{name: "byte cap", oversized: true, max: 3},
		{name: "bad initial boundary", first: `[]`, start: "&from_id=0", max: 3},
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
					t.Fatal("failure did not stop pagination")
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
			body := []byte(tt.first)
			if tt.oversized {
				body = make([]byte, maxAggregateBytes+1)
			}
			paging := &spec.IDPagination{Parameter: "from_id", IDField: "transaction_id", Inclusive: !tt.exclusive, IDSchema: spec.Object{"type": "integer"}}
			err := paginateID(cmd, client, esi.Request{Method: "GET", URL: "https://esi.evetech.net/test?labels=1" + tt.start, Header: http.Header{}}, esi.Response{Body: body}, &options{maxPages: tt.max, format: "json"}, &spec.Registry{}, paging)
			if err == nil || out.Len() != 0 {
				t.Fatal("invalid scan succeeded or emitted partial data", err, out.String())
			}
		})
	}
}

func TestIDPaginationStartAndTermination(t *testing.T) {
	for _, tt := range []struct {
		name, first, next, start string
		inclusive                bool
		want, calls              int
	}{
		{"empty", `[]`, "", "", true, 0, 0},
		{"initial singleton needs probe", `[{"transaction_id":10}]`, `[{"transaction_id":10}]`, "", true, 1, 1},
		{"inclusive start", `[{"transaction_id":10}]`, "", "?from_id=10", true, 1, 0},
		{"exclusive wallet response", `[{"transaction_id":9}]`, `[]`, "?from_id=10", true, 1, 1},
		{"mail start", `[{"transaction_id":9}]`, `[]`, "?from_id=10", false, 1, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			cmd := &cobra.Command{}
			cmd.SetOut(&out)
			cmd.SetContext(context.Background())
			calls := 0
			client := esi.New(time.Second)
			client.HTTP.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				if calls > tt.calls {
					t.Fatal("unexpected terminal request")
				}
				return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(tt.next)), Request: req}, nil
			})
			paging := &spec.IDPagination{Parameter: "from_id", IDField: "transaction_id", Inclusive: tt.inclusive, IDSchema: spec.Object{"type": "integer"}}
			err := paginateID(cmd, client, esi.Request{Method: "GET", URL: "https://esi.evetech.net/test" + tt.start, Header: http.Header{}}, esi.Response{Body: []byte(tt.first)}, &options{maxPages: 2, format: "json"}, &spec.Registry{}, paging)
			var rows []any
			if err != nil || json.Unmarshal(out.Bytes(), &rows) != nil || len(rows) != tt.want || calls != tt.calls {
				t.Fatal("incorrect termination", err, out.String(), calls)
			}
		})
	}
}

func TestIDPaginationCLIAuthenticationOutputAndFailures(t *testing.T) {
	m, d := setupProfiles(t)
	r, err := spec.Bundled()
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range []struct {
		path  string
		entry []string
		extra []string
		id    string
	}{
		{"/characters/{character_id}/wallet/transactions", []string{"character", "wallet", "transactions"}, nil, "transaction_id"},
		{"/corporations/{corporation_id}/wallets/{division}/transactions", []string{"corporation", "wallets", "transactions"}, []string{"corporation_id=1000033", "division=1"}, "transaction_id"},
		{"/characters/{character_id}/mail", []string{"character", "mail"}, []string{"labels=1"}, "mail_id"},
	} {
		op, _, err := r.Find(route.path, "GET")
		if err != nil {
			t.Fatal(err)
		}
		expiry := time.Now().Add(time.Hour)
		if err := m.SaveLogin(context.Background(), auth.Identity{ID: "12345678", Name: "Synthetic Pilot", Scopes: op.Security[0]["OAuth2"], Expires: expiry}, "synthetic-client", &oauth2.Token{AccessToken: "fixture-id-access", RefreshToken: "fixture-refresh", Expiry: expiry}); err != nil {
			t.Fatal(err)
		}
		paging, err := r.IDPagination(op)
		if err != nil {
			t.Fatal(err)
		}
		for _, format := range []string{"json", "jsonl", "table", "jq", "late failure", "first failure", "single page"} {
			t.Run(op.ID+"/"+format, func(t *testing.T) {
				calls := 0
				d.client = func(time.Duration) *esi.Client {
					client := esi.New(time.Second)
					client.HTTP.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
						calls++
						if calls > 2 {
							t.Fatal("unbounded pagination")
						}
						if req.Header.Get("Authorization") != "Bearer fixture-id-access" || strings.Contains(req.URL.Path, "{") {
							t.Fatal("authentication or path substitution failed")
						}
						if route.id == "mail_id" && req.URL.Query().Get("labels") != "1" {
							t.Fatal("mail filter lost")
						}
						body := `[{"mail_id":9223372036854775807,"subject":"Synthetic mail"}]`
						if route.id == "transaction_id" {
							body = `[{"transaction_id":9223372036854775807,"client_id":1,"date":"2026-01-01T00:00:00Z","is_buy":true,"is_personal":true,"journal_ref_id":1,"location_id":1,"quantity":1,"type_id":34,"unit_price":1}]`
						}
						status := 200
						if calls == 2 {
							if req.URL.Query().Get(paging.Parameter) != "9223372036854775807" {
								t.Fatal("integer cursor lost precision")
							}
							if !paging.Inclusive {
								body = `[]`
							}
						}
						if format == "first failure" || format == "late failure" && calls == 2 {
							status, body = 403, `{"error":"synthetic rejection"}`
						}
						if status == 200 {
							response := op.Responses["200"].(map[string]any)
							media := response["content"].(map[string]any)["application/json"].(map[string]any)
							value, err := esi.Decode([]byte(body))
							if err != nil || esi.Validate(r, media["schema"].(map[string]any), value) != nil {
								t.Fatal("fixture violates bundled contract", err)
							}
						}
						return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
					})
					return client
				}
				for _, entry := range [][]string{route.entry, {"api", "call", op.ID}} {
					calls = 0
					var out, diagnostics bytes.Buffer
					root, err := newCommand(&out, &diagnostics, d)
					if err != nil {
						t.Fatal(err)
					}
					args := append(append([]string{}, entry...), route.extra...)
					args = append(args, "--resolve-ids=false", "--compact")
					if format != "single page" {
						args = append(args, "--all-pages", "--max-pages", "2")
					}
					if format == "jsonl" || format == "table" {
						args = append(args, "--output", format)
					}
					if format == "jq" {
						args = append(args, "--jq", ".[0]."+route.id)
					}
					root.SetArgs(args)
					err = root.Execute()
					if format == "late failure" || format == "first failure" {
						wantCode := 7
						if format == "first failure" {
							wantCode = 4
						}
						if ExitCode(err) != wantCode || out.Len() != 0 {
							t.Fatal("wrong failure exit/output", err, out.String())
						}
						continue
					}
					wantCalls := 2
					if format == "single page" {
						wantCalls = 1
					}
					if err != nil || calls != wantCalls || diagnostics.Len() != 0 || !strings.Contains(out.String(), "9223372036854775807") {
						t.Fatal("CLI traversal/output failed", err, out.String(), calls)
					}
					if format == "jq" && out.String() != "9223372036854775807\n" {
						t.Fatal("jq lost ID precision")
					}
					if format == "json" {
						var rows []any
						if json.Unmarshal(out.Bytes(), &rows) != nil || len(rows) != 1 {
							t.Fatal("boundary duplicated", out.String())
						}
					}
				}
			})
		}
	}
}

func TestIDPaginationCLIValidationAndHelp(t *testing.T) {
	isolateConfig(t)
	for _, value := range []string{"", "0", "-1", "1.5", "9223372036854775808", "opaque"} {
		out, _, err := execute(t, "character", "wallet", "transactions", "query.from_id="+value, "--all-pages", "--dry-run", "--character", "12345678")
		if ExitCode(err) != 2 || out != "" {
			t.Fatal("invalid ID cursor accepted", value, err, out)
		}
	}
	for _, entry := range [][]string{{"character", "mail"}, {"character", "wallet", "transactions"}} {
		out, _, err := execute(t, append(append([]string{}, entry...), "--page", "1", "--all-pages", "--dry-run")...)
		if ExitCode(err) != 2 || out != "" {
			t.Fatal("--page accepted for ID pagination", err, out)
		}
		out, _, err = execute(t, append(append([]string{}, entry...), "--help")...)
		if err != nil || !strings.Contains(out, "deduplicates") || !strings.Contains(out, "terminal") {
			t.Fatal("missing pagination help", err, out)
		}
	}
	out, _, err := execute(t, "character", "wallet", "transactions", "query.from_id=9223372036854775807", "--all-pages", "--dry-run", "--compact", "--character", "12345678")
	if err != nil || !strings.Contains(out, "from_id=9223372036854775807") || strings.Contains(out, "Bearer") {
		t.Fatal("dry-run failed", err, out)
	}
}
