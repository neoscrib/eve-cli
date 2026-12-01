package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/neoscrib/eve-cli/internal/auth"
	"github.com/neoscrib/eve-cli/internal/esi"
	"github.com/neoscrib/eve-cli/internal/spec"
	"golang.org/x/oauth2"
)

func TestBodyFieldsDryRunAndSourceConflicts(t *testing.T) {
	isolateConfig(t)
	out, diagnostics, err := execute(t, "api", "post", "/characters/12345678/mail/labels", "body.name=Hello=a=b", "body.color=#ffffff", "--dry-run", "--compact")
	if err != nil || diagnostics != "" {
		t.Fatal(err, diagnostics)
	}
	var req esi.Request
	if json.Unmarshal([]byte(out), &req) != nil || req.Method != "POST" || req.Header.Get("Authorization") != "" || string(req.Body) != `{"color":"#ffffff","name":"Hello=a=b"}` {
		t.Fatal(out)
	}
	for _, args := range [][]string{
		{"api", "post", "/characters/12345678/mail/labels", "body.name=hello", "--body", "{}"},
		{"api", "post", "/characters/12345678/mail/labels", "body.name=hello", "--body", ""},
		{"api", "post", "/characters/12345678/mail/labels", "body.name=hello", "--body-file", "-"},
		{"api", "post", "/characters/12345678/mail/labels", "body.name=hello", "--body-file", "missing.json"},
		{"api", "post", "/characters/12345678/mail/labels", "body.color=not-a-color"},
		{"api", "put", "/characters/12345678/mail/42", "body.read=yes"},
		{"api", "post", "/universe/names", "body.ids=34"},
		{"api", "get", "/status", "body.name=hello"},
	} {
		out, _, err := execute(t, append(args, "--dry-run")...)
		if ExitCode(err) != 2 || out != "" {
			t.Fatal("invalid body arguments accepted", args, err, out)
		}
		if strings.Contains(strings.Join(args, " "), "--body") && !strings.Contains(err.Error(), "cannot be combined") {
			t.Fatal("source conflict was not detected before opening/reading the input", err)
		}
	}
}

func TestBodyFieldsAuthenticatedWrites(t *testing.T) {
	m, d := setupProfiles(t)
	r, err := spec.Bundled()
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		id, method, path string
		args             []string
		status           int
		response         string
	}{
		{"PostCharactersCharacterIdMailLabels", "POST", "/characters/12345678/mail/labels", []string{"body.name=Synthetic label", "body.color=#ffffff"}, 201, `1`},
		{"PutCharactersCharacterIdMailMailId", "PUT", "/characters/12345678/mail/42", []string{"mail_id=42", "body.read=true", "body.labels=3", "body.labels=1"}, 204, ""},
	} {
		op, _, err := r.Find(tt.id, tt.method)
		if err != nil {
			t.Fatal(err)
		}
		expiry := time.Now().Add(time.Hour)
		if err := m.SaveLogin(context.Background(), auth.Identity{ID: "12345678", Name: "Synthetic Pilot", Scopes: op.Security[0]["OAuth2"], Expires: expiry}, "synthetic-client", &oauth2.Token{AccessToken: "fixture-body-access", RefreshToken: "fixture-refresh", Expiry: expiry}); err != nil {
			t.Fatal(err)
		}
		calls := 0
		d.client = func(time.Duration) *esi.Client {
			client := esi.New(time.Second)
			client.HTTP.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.Method != tt.method || req.URL.Path != tt.path || req.Header.Get("Authorization") != "Bearer fixture-body-access" || req.Header.Get("Content-Type") != "application/json" {
					t.Fatal("incorrect authenticated write", req.Method, req.URL)
				}
				body, err := io.ReadAll(req.Body)
				if err != nil {
					t.Fatal(err)
				}
				value, err := esi.Decode(body)
				schema, serr := r.JSONBodySchema(op)
				if err != nil || serr != nil || esi.Validate(r, schema, value) != nil {
					t.Fatal("write violated the specification", string(body), err, serr)
				}
				if tt.method == "PUT" && string(body) != `{"labels":[3,1],"read":true}` {
					t.Fatal("array order changed", string(body))
				}
				return &http.Response{StatusCode: tt.status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(tt.response)), Request: req}, nil
			})
			return client
		}
		var out, diagnostics bytes.Buffer
		root, err := newCommand(&out, &diagnostics, d)
		if err != nil {
			t.Fatal(err)
		}
		root.SetArgs(append([]string{"api", "call", tt.id}, tt.args...))
		if err := root.Execute(); err != nil || diagnostics.Len() != 0 || calls != 1 {
			t.Fatal("write failed", err, out.String(), diagnostics.String(), calls)
		}
		if tt.status == 204 && out.String() != "null\n" {
			t.Fatal("empty response changed JSON representation", out.String())
		}
	}
}

func TestBodyFieldsCompletionAndHelp(t *testing.T) {
	isolateConfig(t)
	for _, method := range []string{"call", "put"} {
		out, _, err := execute(t, "__complete", "api", method, "PutCharactersCharacterIdMailMailId", "body.")
		if err != nil || !strings.Contains(out, "body.labels=\tbody array of integer") || !strings.Contains(out, "body.read=\tbody boolean") {
			t.Fatal("body completion missing", err, out)
		}
	}
	out, _, err := execute(t, "api", "put", "--help")
	if err != nil || !strings.Contains(out, "WRITE") || !strings.Contains(out, "body.field=value") || !strings.Contains(out, "Strings are literal") {
		t.Fatal("body syntax missing from help", err, out)
	}
}

func TestCompleteBodyFileAndStdinRemainSupported(t *testing.T) {
	isolateConfig(t)
	path := filepath.Join(t.TempDir(), "body.json")
	if err := os.WriteFile(path, []byte(`{"labels":[],"read":false}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{path, "-"} {
		var out, diagnostics bytes.Buffer
		root, err := New(&out, &diagnostics)
		if err != nil {
			t.Fatal(err)
		}
		root.SetIn(strings.NewReader(`{"labels":[],"read":false}`))
		root.SetArgs([]string{"api", "put", "/characters/12345678/mail/42", "--body-file", source, "--dry-run"})
		if err := root.Execute(); err != nil || diagnostics.Len() != 0 {
			t.Fatal(err, diagnostics.String())
		}
		var req esi.Request
		if json.Unmarshal(out.Bytes(), &req) != nil {
			t.Fatal(out.String())
		}
		var compact bytes.Buffer
		if json.Compact(&compact, req.Body) != nil || compact.String() != `{"labels":[],"read":false}` {
			t.Fatal("body-file JSON changed", out.String())
		}
	}
}
