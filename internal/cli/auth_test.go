package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/neoscrib/eve-cli/internal/auth"
	"github.com/neoscrib/eve-cli/internal/config"
	"github.com/neoscrib/eve-cli/internal/esi"
	"github.com/neoscrib/eve-cli/internal/spec"
	"golang.org/x/oauth2"
)

func setupProfiles(t *testing.T) (*auth.Manager, dependencies) {
	t.Helper()
	isolateConfig(t)
	c, e := config.Load()
	if e != nil {
		t.Fatal(e)
	}
	c.ClientID = "synthetic-client"
	c.CredentialStore = "file"
	if e = config.Save(c); e != nil {
		t.Fatal(e)
	}
	p, _ := config.Path()
	m, e := auth.NewManager(filepath.Dir(p), "file", nil)
	if e != nil {
		t.Fatal(e)
	}
	for _, id := range []string{"12345678", "23456789"} {
		scopes := []string{"esi-skills.read_skills.v1"}
		if id == "23456789" {
			scopes = nil
		}
		expiry := time.Now().Add(time.Hour)
		e = m.SaveLogin(context.Background(), auth.Identity{ID: id, Name: "Pilot " + id, Scopes: scopes, Expires: expiry}, c.ClientID, &oauth2.Token{AccessToken: "fixture-access-" + id, RefreshToken: "fixture-refresh-" + id, TokenType: "Bearer", Expiry: expiry})
		if e != nil {
			t.Fatal(e)
		}
	}
	return m, dependencies{manager: func(string, string, auth.Provider) (*auth.Manager, error) { return m, nil }}
}
func TestCharacterCommandsNeverPrintTokens(t *testing.T) {
	_, d := setupProfiles(t)
	for _, args := range [][]string{{"characters", "list"}, {"auth", "status"}, {"characters", "use", "23456789"}, {"characters", "use", "Pilot 12345678"}} {
		var out, errOut bytes.Buffer
		c, e := newCommand(&out, &errOut, d)
		if e != nil {
			t.Fatal(e)
		}
		c.SetArgs(args)
		if e = c.Execute(); e != nil {
			t.Fatal(e)
		}
		if !json.Valid(out.Bytes()) || strings.Contains(out.String(), "fixture-access") || strings.Contains(out.String(), "fixture-refresh") || errOut.Len() != 0 {
			t.Fatalf("credential output leak: %s %s", out.String(), errOut.String())
		}
	}
}
func TestAuthenticatedDispatchAndSelection(t *testing.T) {
	m, d := setupProfiles(t)
	calls := 0
	d.client = func(time.Duration) *esi.Client {
		c := esi.New(time.Second)
		c.HTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.URL.Path != "/characters/12345678/skills" || r.Header.Get("Authorization") != "Bearer fixture-access-12345678" {
				t.Errorf("wrong identity dispatched: %s", r.URL.Path)
			}
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"skills":[],"total_sp":0}`)), Request: r}, nil
		})
		return c
	}
	var out, errOut bytes.Buffer
	c, e := newCommand(&out, &errOut, d)
	if e != nil {
		t.Fatal(e)
	}
	c.SetArgs([]string{"api", "call", "GetCharactersCharacterIdSkills"})
	if e = c.Execute(); e != nil {
		t.Fatal(e)
	}
	if calls != 1 || !json.Valid(out.Bytes()) || strings.Contains(out.String(), "fixture-access") {
		t.Fatal("bad authenticated output")
	}
	_, e = m.Use(context.Background(), "23456789")
	if e != nil {
		t.Fatal(e)
	}
	out.Reset()
	c, _ = newCommand(&out, &errOut, d)
	c.SetArgs([]string{"api", "call", "GetCharactersCharacterIdSkills"})
	e = c.Execute()
	if ExitCode(e) != 4 || calls != 1 || out.Len() != 0 {
		t.Fatalf("missing scopes: %v", e)
	}
	c, _ = newCommand(&out, &errOut, d)
	c.SetArgs([]string{"api", "get", "/characters/12345678/skills"})
	if e = c.Execute(); e == nil || calls != 1 {
		t.Fatal("profile mismatch ignored")
	}
}
func TestDryRunUsesProfileWithoutCredentials(t *testing.T) {
	_, d := setupProfiles(t)
	var out, errOut bytes.Buffer
	c, _ := newCommand(&out, &errOut, d)
	c.SetArgs([]string{"api", "call", "GetCharactersCharacterIdSkills", "--dry-run"})
	if e := c.Execute(); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(out.String(), "/characters/12345678/skills") || strings.Contains(out.String(), "fixture-") || strings.Contains(out.String(), "Authorization") {
		t.Fatal(out.String())
	}
}
func TestCharacterEnvironmentSelection(t *testing.T) {
	_, d := setupProfiles(t)
	t.Setenv("EVE_CHARACTER_ID", "23456789")
	var out, errOut bytes.Buffer
	c, _ := newCommand(&out, &errOut, d)
	c.SetArgs([]string{"api", "call", "GetCharactersCharacterIdSkills", "--dry-run"})
	if e := c.Execute(); e != nil || !strings.Contains(out.String(), "/characters/23456789/skills") {
		t.Fatalf("%s %v", out.String(), e)
	}
	out.Reset()
	c, _ = newCommand(&out, &errOut, d)
	c.SetArgs([]string{"api", "call", "GetCharactersCharacterIdSkills", "--character", "12345678", "--dry-run"})
	if e := c.Execute(); e != nil || !strings.Contains(out.String(), "/characters/12345678/skills") {
		t.Fatalf("%s %v", out.String(), e)
	}
}
func TestLogoutDoesNotSwitchProfiles(t *testing.T) {
	m, d := setupProfiles(t)
	var out bytes.Buffer
	c, _ := newCommand(&out, &out, d)
	c.SetArgs([]string{"auth", "logout"})
	if e := c.Execute(); e != nil {
		t.Fatal(e)
	}
	p, e := m.List(context.Background())
	if e != nil || p.Active != "" || len(p.Characters) != 1 {
		t.Fatal(p, e)
	}
}
func TestLoginValidatesConfigurationOffline(t *testing.T) {
	isolateConfig(t)
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.RedirectURI = "http://localhost:42832/callback"
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"auth", "login"}, {"auth", "login", "scope=made-up-scope"}, {"auth", "login", "--login-timeout", "0s"}} {
		out, _, e := execute(t, args...)
		if e == nil || out != "" {
			t.Fatalf("%v: %s %v", args, out, e)
		}
	}
	out, _, e := execute(t, "auth", "scopes")
	if e != nil || !strings.Contains(out, "esi-skills.read_skills.v1") {
		t.Fatal(e)
	}
}

func TestClientIDDefaultsAndOverrides(t *testing.T) {
	for _, tt := range []struct {
		name, saved, environment, want string
	}{
		{"no config", "", "", config.DefaultClientID},
		{"legacy config", `{"credential_store":"file"}`, "", config.DefaultClientID},
		{"empty saved ID", `{"client_id":""}`, "", config.DefaultClientID},
		{"saved override", `{"client_id":"saved-client"}`, "", "saved-client"},
		{"environment override", `{"client_id":"saved-client"}`, "environment-client", "environment-client"},
		{"environment without config", "", "environment-client", "environment-client"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			isolateConfig(t)
			t.Setenv("EVE_CLIENT_ID", tt.environment)
			path, err := config.Path()
			if err != nil {
				t.Fatal(err)
			}
			if tt.saved != "" {
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(tt.saved), 0600); err != nil {
					t.Fatal(err)
				}
			}
			cfg, err := authConfig()
			if err != nil || cfg.ClientID != tt.want {
				t.Fatalf("client ID = %q, want %q; error: %v", cfg.ClientID, tt.want, err)
			}
			attempt, err := auth.Begin(auth.Metadata{AuthorizationEndpoint: "https://login.eveonline.com/authorize"}, cfg.ClientID, cfg.RedirectURI, []string{"esi-skills.read_skills.v1"})
			if err != nil {
				t.Fatal(err)
			}
			u, err := url.Parse(attempt.URL)
			if err != nil || u.Query().Get("client_id") != tt.want || u.Query().Get("redirect_uri") != cfg.RedirectURI || u.Query().Get("code_challenge_method") != "S256" {
				t.Fatal("incorrect public-client authorization request")
			}
			if tt.saved == "" {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatal("loading defaults unexpectedly created configuration")
				}
			}
		})
	}
}

func TestClientIDOverrideCannotReuseOtherAppTokens(t *testing.T) {
	_, d := setupProfiles(t)
	t.Setenv("EVE_CLIENT_ID", "other-client")
	d.client = func(time.Duration) *esi.Client {
		c := esi.New(time.Second)
		c.HTTP.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
			t.Fatal("client ID mismatch reached ESI")
			return nil, nil
		})
		return c
	}
	var out, errOut bytes.Buffer
	c, err := newCommand(&out, &errOut, d)
	if err != nil {
		t.Fatal(err)
	}
	c.SetArgs([]string{"api", "call", "GetCharactersCharacterIdSkills"})
	if err := c.Execute(); err == nil || !strings.Contains(err.Error(), "different client_id") || out.Len() != 0 {
		t.Fatalf("expected client ID mismatch without stdout, got %q: %v", out.String(), err)
	}
}

func TestCannotSilentlyChangeCredentialBackends(t *testing.T) {
	_, d := setupProfiles(t)
	var out bytes.Buffer
	c, _ := newCommand(&out, &out, d)
	c.SetArgs([]string{"config", "set", "credential_store", "keyring"})
	if e := c.Execute(); e == nil || !strings.Contains(e.Error(), "logout --all") {
		t.Fatal(e)
	}
	cfg, _ := config.Load()
	if cfg.CredentialStore != "file" {
		t.Fatal("backend changed")
	}
}

func TestLoginScopeSelection(t *testing.T) {
	r := &spec.Registry{Operations: []spec.Operation{
		{Security: []map[string][]string{{"OAuth2": {"scope.read", "scope.write"}}}},
		{Security: []map[string][]string{{"OAuth2": {"scope.read"}}}},
	}}
	for _, tt := range []struct {
		name        string
		flags, args []string
		all         bool
		want        string
		bad         bool
	}{
		{name: "default identity only", want: ""},
		{name: "all sorted and deduplicated", all: true, want: "scope.read,scope.write"},
		{name: "explicit scopes", flags: []string{"scope.read"}, want: "scope.read"},
		{name: "positional scopes", args: []string{"scope=scope.write,scope.read", "scope=scope.read"}, want: "scope.read,scope.write"},
		{name: "all with explicit flags", all: true, flags: []string{"scope.read"}, bad: true},
		{name: "all with positional scopes", all: true, args: []string{"scope=scope.read"}, bad: true},
		{name: "unknown scope", flags: []string{"unknown"}, bad: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, e := loginScopes(r, tt.flags, tt.args, tt.all)
			if (e != nil) != tt.bad {
				t.Fatal(e)
			}
			if !tt.bad && strings.Join(got, ",") != tt.want {
				t.Fatalf("got %v want %s", got, tt.want)
			}
		})
	}
	// The actual OAuth request contains every discovered scope, including writes.
	scopes, e := loginScopes(r, nil, nil, true)
	if e != nil {
		t.Fatal(e)
	}
	attempt, e := auth.Begin(auth.Metadata{AuthorizationEndpoint: "https://login.eveonline.com/authorize"}, "synthetic-client", "http://127.0.0.1:42832/callback", scopes)
	if e != nil {
		t.Fatal(e)
	}
	u, _ := url.Parse(attempt.URL)
	if u.Query().Get("scope") != "scope.read scope.write" {
		t.Fatal("authorization scopes differ", u.Query().Get("scope"))
	}
}

func TestAllScopesFlagValidation(t *testing.T) {
	isolateConfig(t)
	for _, args := range [][]string{
		{"auth", "login", "--all-scopes", "--scopes", "esi-skills.read_skills.v1"},
		{"auth", "login", "--all-scopes", "--scopes="},
		{"auth", "login", "--all-scopes", "scope=esi-skills.read_skills.v1"},
	} {
		out, _, e := execute(t, args...)
		if e == nil || !strings.Contains(e.Error(), "cannot be combined") || out != "" {
			t.Fatalf("%v: %q %v", args, out, e)
		}
	}
	out, _, e := execute(t, "auth", "login", "--help")
	if e != nil || !strings.Contains(out, "--all-scopes") {
		t.Fatal("all-scopes missing from help", e)
	}
}
