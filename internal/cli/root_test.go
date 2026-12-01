package cli

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func execute(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	c, e := New(&out, &errOut)
	if e != nil {
		t.Fatal(e)
	}
	c.SetArgs(args)
	e = c.Execute()
	return out.String(), errOut.String(), e
}
func TestOfflineCommands(t *testing.T) {
	isolateConfig(t)
	for _, args := range [][]string{{"api", "list", "filter=skills"}, {"api", "describe", "GetCharactersCharacterIdSkills"}, {"version"}, {"config", "show"}, {"config", "path"}} {
		out, diagnostics, e := execute(t, args...)
		if e != nil || diagnostics != "" || !json.Valid([]byte(out)) {
			t.Fatalf("%v: %q %q %v", args, out, diagnostics, e)
		}
	}
}
func TestDryRun(t *testing.T) {
	isolateConfig(t)
	out, stderr, e := execute(t, "api", "get", "/markets/10000002/orders/", "order_type=sell", "type_id=34", "--dry-run", "--compact")
	if e != nil || stderr != "" {
		t.Fatalf("%s %v", stderr, e)
	}
	if !strings.Contains(out, "https://esi.evetech.net/markets/10000002/orders?order_type=sell") || !json.Valid([]byte(out)) {
		t.Fatal(out)
	}
}
func TestNoCredentialHeaders(t *testing.T) {
	isolateConfig(t)
	for _, header := range []string{"Authorization=secret", "authorization=secret", "Proxy-Authorization=secret", "Cookie=secret"} {
		out, _, e := execute(t, "api", "get", "/status", "--header", header, "--dry-run")
		if e == nil || strings.Contains(out, "secret") {
			t.Fatalf("%s: %q %v", header, out, e)
		}
	}
}
func TestPrivateFailsBeforeNetwork(t *testing.T) {
	isolateConfig(t)
	out, _, e := execute(t, "api", "get", "/characters/12345678/skills")
	if e == nil || !strings.Contains(e.Error(), "SSO") || out != "" {
		t.Fatalf("%q %v", out, e)
	}
}
func TestBodyStdin(t *testing.T) {
	isolateConfig(t)
	var out bytes.Buffer
	c, e := New(&out, &out)
	if e != nil {
		t.Fatal(e)
	}
	c.SetIn(strings.NewReader(`[34,35]`))
	c.SetArgs([]string{"api", "post", "/universe/names", "--body-file", "-", "--dry-run"})
	if e := c.Execute(); e != nil {
		t.Fatal(e)
	}
	if !json.Valid(out.Bytes()) {
		t.Fatal(out.String())
	}
}
func TestUsageErrorsHaveNoStdout(t *testing.T) {
	isolateConfig(t)
	for _, args := range [][]string{{"api", "get", "/status", "bad"}, {"api", "get", "/status", "unknown=1"}, {"api", "get", "/status", "--timeout", "0s"}, {"api", "get", "/status", "--compatibility-date", "bad"}, {"api", "get", "/status", "--datasource", "other"}, {"api", "get", "/status", "--all-pages"}} {
		out, _, e := execute(t, args...)
		if e == nil || out != "" {
			t.Errorf("%v: %q %v", args, out, e)
		}
	}
}
func TestConfig(t *testing.T) {
	isolateConfig(t)
	if _, _, e := execute(t, "config", "set", "compatibility_date", "2026-08-19"); e != nil {
		t.Fatal(e)
	}
	out, _, e := execute(t, "api", "get", "/status", "--dry-run")
	if e != nil || !strings.Contains(out, "2026-08-19") {
		t.Fatalf("%s %v", out, e)
	}
}

func isolateConfig(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "cache"))
	t.Setenv("LOCALAPPDATA", filepath.Join(dir, "cache"))
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("APPDATA", dir)
	t.Setenv("HOME", dir)
}
