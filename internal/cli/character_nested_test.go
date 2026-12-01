package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/neoscrib/eve-cli/internal/auth"
	"github.com/neoscrib/eve-cli/internal/esi"
	"github.com/neoscrib/eve-cli/internal/spec"
	"golang.org/x/oauth2"
)

func TestNestedCharacterResourcesKeepProfileAndResourceIDsSeparate(t *testing.T) {
	m, d := setupProfiles(t)
	r, err := spec.Bundled()
	if err != nil {
		t.Fatal(err)
	}
	var scopes []string
	for _, op := range r.Operations {
		if isCharacterResource(op) && op.Method == "GET" {
			for _, requirement := range op.Security {
				scopes = append(scopes, requirement["OAuth2"]...)
			}
		}
	}
	expiry := time.Now().Add(time.Hour)
	if err := m.SaveLogin(context.Background(), auth.Identity{ID: "12345678", Name: "Synthetic Pilot", Scopes: scopes, Expires: expiry}, "synthetic-client", &oauth2.Token{AccessToken: "fixture-access", RefreshToken: "fixture-refresh", Expiry: expiry}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	d.client = func(time.Duration) *esi.Client {
		c := esi.New(time.Second)
		c.HTTP.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			if req.Method != "GET" {
				t.Fatal("nested shortcut attempted a write")
			}
			header := http.Header{}
			body := `[]`
			if req.URL.Path == "/characters/23456789" {
				if req.Header.Get("Authorization") != "" {
					t.Fatal("public character lookup leaked a token")
				}
				body = `{"birthday":"2020-01-01T00:00:00Z","bloodline_id":1,"corporation_id":987654321,"gender":"male","name":"Synthetic Public Pilot","race_id":1,"achievement_score":0}`
			} else {
				if req.Header.Get("Authorization") != "Bearer fixture-access" {
					t.Fatal("wrong authorizing character")
				}
				switch req.URL.Path {
				case "/characters/12345678/wallet":
					body = `123.45`
				case "/characters/12345678/wallet/journal":
					header.Set("X-Pages", "2")
					id := "9223372036854775807"
					if req.URL.Query().Get("page") == "2" {
						id = "9223372036854775806"
					}
					body = fmt.Sprintf(`[{"date":"2026-01-01T00:00:00Z","id":%s,"ref_type":"player_donation","description":"Synthetic journal entry"}]`, id)
				case "/characters/12345678/wallet/transactions":
					if req.URL.Query().Get("from_id") != "9223372036854775807" {
						t.Fatal("transaction cursor lost integer precision", req.URL)
					}
				case "/characters/12345678/mail":
				case "/characters/12345678/mail/9223372036854775807":
					body = `{"body":"Synthetic mail body"}`
				case "/characters/12345678/contracts/13579/items":
				case "/characters/12345678/calendar/24680/attendees":
				case "/characters/12345678/industry/jobs":
					if req.URL.Query().Get("include_completed") != "true" {
						t.Fatal("boolean query was not forwarded")
					}
				default:
					t.Fatal("resource ID was inferred or replaced", req.URL)
				}
			}
			// Keep response fixtures aligned with the bundled contract as it evolves.
			op, _, err := r.Find(req.URL.Path, "GET")
			if err != nil {
				t.Fatal(err)
			}
			response := op.Responses["200"].(map[string]any)
			content := response["content"].(map[string]any)["application/json"].(map[string]any)
			value, err := esi.Decode([]byte(body))
			if err != nil {
				t.Fatal(err)
			}
			if err := esi.Validate(r, content["schema"].(map[string]any), value); err != nil {
				t.Fatalf("invalid response fixture for %s: %v", op.ID, err)
			}
			return &http.Response{StatusCode: 200, Header: header, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
		})
		return c
	}
	run := func(args ...string) (string, error) {
		t.Helper()
		var out, diagnostics bytes.Buffer
		root, err := newCommand(&out, &diagnostics, d)
		if err != nil {
			t.Fatal(err)
		}
		root.SetArgs(append([]string{"character"}, args...))
		err = root.Execute()
		if diagnostics.Len() != 0 {
			t.Fatal("unexpected diagnostics", diagnostics.String())
		}
		return out.String(), err
	}
	for _, tt := range []struct {
		args []string
		code int
	}{
		{[]string{"mail", "get"}, 2},
		{[]string{"contracts", "items"}, 2},
		{[]string{"calendar", "attendees"}, 2},
		{[]string{"mail", "get", "mail_id=42", "character_id=23456789"}, 2},
		{[]string{"wallet", "journal", "--character", "23456789"}, 4},
		{[]string{"mail", "get", "mail_id=42", "unknown=value"}, 2},
	} {
		out, err := run(tt.args...)
		if ExitCode(err) != tt.code || out != "" || calls != 0 {
			t.Fatalf("%v should fail before HTTP: %v %s", tt.args, err, out)
		}
	}
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"wallet", "--compact"}, "123.45"},
		{[]string{"wallet", "journal", "--all-pages", "--max-pages", "2", "--compact"}, "9223372036854775806"},
		{[]string{"wallet", "transactions", "from_id=9223372036854775807"}, "[]"},
		{[]string{"mail"}, "[]"},
		{[]string{"mail", "get", "mail_id=9223372036854775807", "--jq", ".body"}, "Synthetic mail body"},
		{[]string{"contracts", "items", "path.contract_id=13579"}, "[]"},
		{[]string{"calendar", "attendees", "event_id=24680"}, "[]"},
		{[]string{"industry", "jobs", "include_completed=true"}, "[]"},
		{[]string{"get", "character_id=23456789"}, "Synthetic Public Pilot"},
	} {
		out, err := run(tt.args...)
		if err != nil || !json.Valid([]byte(out)) || !strings.Contains(out, tt.want) {
			t.Fatalf("%v: %v %s", tt.args, err, out)
		}
	}
	if calls != 10 {
		t.Fatal("unexpected HTTP request count", calls)
	}
}

func TestNestedCharacterCompletionAndDoubleDash(t *testing.T) {
	isolateConfig(t)
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"__complete", "character", "wallet", "j"}, "journal\t"},
		{[]string{"__complete", "character", "mail", "g"}, "get\t"},
		{[]string{"__complete", "character", "calendar", "get", "event"}, "event_id=\tpath integer"},
		{[]string{"__complete", "character", "mail", "get", "path.mail"}, "path.mail_id=\tpath integer"},
	} {
		out, _, err := execute(t, tt.args...)
		if err != nil || !strings.Contains(out, tt.want) {
			t.Fatalf("%v: completion missing %s: %v %s", tt.args, tt.want, err, out)
		}
	}
	out, _, err := execute(t, "character", "mail", "get", "--dry-run", "--character", "12345678", "--", "path.mail_id=42")
	if err != nil {
		t.Fatal(err)
	}
	var req esi.Request
	if err := json.Unmarshal([]byte(out), &req); err != nil || !strings.HasSuffix(req.URL, "/characters/12345678/mail/42") || req.Header.Get("Authorization") != "" {
		t.Fatal("double-dash or redacted preview behavior changed", req, err)
	}
}
