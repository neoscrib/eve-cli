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

func TestEveryCharacterShortcutMatchesItsOperation(t *testing.T) {
	isolateConfig(t)
	r, err := spec.Bundled()
	if err != nil {
		t.Fatal(err)
	}
	root, err := New(io.Discard, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, op := range r.Operations {
		parts := strings.Split(strings.Trim(op.Path, "/"), "/")
		if op.Method != "GET" || len(parts) < 2 || parts[0] != "characters" || parts[1] != "{character_id}" {
			continue
		}
		commandPath := []string{"character"}
		for _, part := range parts[2:] {
			if !strings.HasPrefix(part, "{") {
				commandPath = append(commandPath, strings.ReplaceAll(part, "_", "-"))
			}
		}
		if strings.HasPrefix(parts[len(parts)-1], "{") {
			commandPath = append(commandPath, "get")
		}
		t.Run(op.ID, func(t *testing.T) {
			c, rest, err := root.Find(commandPath)
			if err != nil || len(rest) != 0 || c.RunE == nil || !strings.Contains(c.Long, op.ID) || !strings.Contains(c.Long, op.Path) {
				t.Fatalf("operation not exposed correctly: %s: %v", op.ID, err)
			}
			for _, requirement := range op.Security {
				for _, scopes := range requirement {
					for _, scope := range scopes {
						if !strings.Contains(c.Long, scope) {
							t.Fatalf("help omits scope %s", scope)
						}
					}
				}
			}
			// Run each actual help example offline and compare its request with api call.
			example := strings.Fields(c.Example)
			extra := []string{"--character", "12345678", "--dry-run", "--output", "json"}
			aliasArgs := append(append([]string{}, example[1:]...), extra...)
			alias, diagnostics, err := execute(t, aliasArgs...)
			if err != nil || diagnostics != "" {
				t.Fatalf("help example failed: %s: %v %s", c.Example, err, diagnostics)
			}
			genericArgs := append([]string{"api", "call", op.ID}, example[len(commandPath)+1:]...)
			generic, _, err := execute(t, append(genericArgs, extra...)...)
			if err != nil || generic != alias {
				t.Fatalf("shortcut differs from api call: %v\n%s\n%s", err, alias, generic)
			}
			var req esi.Request
			if err := json.Unmarshal([]byte(alias), &req); err != nil {
				t.Fatal(err)
			}
			u, err := url.Parse(req.URL)
			if err != nil || req.Method != "GET" || !strings.HasPrefix(u.Path, "/characters/12345678") || strings.ContainsAny(u.Path, "{}") || req.Header.Get("Authorization") != "" {
				t.Fatalf("unsafe or incorrect request preview: %+v", req)
			}
		})
		checked++
	}
	if checked == 0 {
		t.Fatal("no character shortcuts checked")
	}
}

func TestCharacterDiscoveryIncludesNestedReadsAndRejectsWritesAndAmbiguity(t *testing.T) {
	r := &spec.Registry{Operations: []spec.Operation{
		{ID: "Read", Method: "GET", Path: "/characters/{character_id}/skills"},
		{ID: "Write", Method: "PUT", Path: "/characters/{character_id}/skills"},
		{ID: "Nested", Method: "GET", Path: "/characters/{character_id}/mail/{mail_id}"},
		{ID: "Other", Method: "GET", Path: "/corporations/{corporation_id}/skills"},
		{ID: "CollisionA", Method: "GET", Path: "/characters/{character_id}/foo_bar"},
		{ID: "CollisionB", Method: "GET", Path: "/characters/{character_id}/foo-bar"},
		{ID: "Future", Method: "GET", Path: "/characters/{character_id}/new-resource"},
	}}
	root := &cobra.Command{Use: "eve"}
	addCharacter(root, r, &options{})
	parent, _, err := root.Find([]string{"character"})
	if err != nil {
		t.Fatal(err)
	}
	commands := parent.Commands()
	if len(commands) != 3 || commands[0].Name() != "mail" || commands[1].Name() != "new-resource" || commands[2].Name() != "skills" || strings.Contains(commands[2].Long, "Write") {
		t.Fatalf("unexpected shortcut discovery: %v", commands)
	}
	mail := directChild(parent, "mail")
	if detail := directChild(mail, "get"); detail == nil || !strings.Contains(detail.Long, "Nested") {
		t.Fatal("nested character detail was not discovered")
	}
	empty := &cobra.Command{Use: "eve"}
	addCharacter(empty, &spec.Registry{}, &options{})
	if empty.HasSubCommands() {
		t.Fatal("empty registry created a nonfunctional command")
	}
}

func TestCharacterShortcutsShareAuthenticationOutputAndPagination(t *testing.T) {
	m, d := setupProfiles(t)
	expiry := time.Now().Add(time.Hour)
	scopes := []string{"esi-skills.read_skills.v1", "esi-skills.read_skillqueue.v1", "esi-wallet.read_character_wallet.v1", "esi-assets.read_assets.v1"}
	if err := m.SaveLogin(context.Background(), auth.Identity{ID: "12345678", Name: "Synthetic Pilot", Scopes: scopes, Expires: expiry}, "synthetic-client", &oauth2.Token{AccessToken: "fixture-access", RefreshToken: "fixture-refresh", Expiry: expiry}); err != nil {
		t.Fatal(err)
	}
	lookups := 0
	d.client = func(time.Duration) *esi.Client {
		client := esi.New(time.Second)
		client.HTTP.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
			header := http.Header{}
			var body string
			if req.URL.Path == "/universe/names" {
				lookups++
				if req.Header.Get("Authorization") != "" {
					t.Fatal("name lookup leaked character credentials")
				}
				body = `[{"id":3300,"name":"Synthetic Skill","category":"inventory_type"}]`
			} else {
				if req.Method != "GET" || req.Header.Get("Authorization") != "Bearer fixture-access" {
					t.Fatal("shortcut bypassed authenticated dispatcher")
				}
				switch req.URL.Path {
				case "/characters/12345678/skills":
					body = `{"skills":[{"skill_id":3300,"trained_skill_level":5}],"total_sp":256000}`
				case "/characters/12345678/skillqueue":
					body = `[{"skill_id":3300,"finished_level":5,"queue_position":0}]`
				case "/characters/12345678/wallet":
					body = `123.45`
				case "/characters/12345678/assets":
					header.Set("X-Pages", "2")
					body = `[{"item_id":9223372036854775807}]`
					if req.URL.Query().Get("page") == "2" {
						body = `[{"item_id":9223372036854775806}]`
					}
				default:
					t.Fatalf("unexpected request %s", req.URL)
				}
			}
			return &http.Response{StatusCode: 200, Header: header, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
		})
		return client
	}
	run := func(args ...string) string {
		t.Helper()
		var out, diagnostics bytes.Buffer
		root, err := newCommand(&out, &diagnostics, d)
		if err != nil {
			t.Fatal(err)
		}
		root.SetArgs(args)
		if err := root.Execute(); err != nil || diagnostics.Len() != 0 {
			t.Fatalf("%v: %v %s", args, err, diagnostics.String())
		}
		return out.String()
	}
	for _, tt := range []struct{ name, operation string }{
		{"skills", "GetCharactersCharacterIdSkills"},
		{"skillqueue", "GetCharactersCharacterIdSkillqueue"},
		{"wallet", "GetCharactersCharacterIdWallet"},
		{"assets", "GetCharactersCharacterIdAssets"},
	} {
		got := run("character", tt.name)
		if want := run("api", "call", tt.operation); got != want || !json.Valid([]byte(got)) {
			t.Fatalf("%s changed API output: %s", tt.name, got)
		}
	}
	if out := run("character", "skillqueue", "--output", "table"); !strings.Contains(out, "Synthetic Skill (3300)") || lookups != 1 {
		t.Fatal("skill queue name resolution failed", out)
	}
	if out := run("character", "skillqueue", "--jq", ".[0].finished_level", "--compact"); out != "5\n" {
		t.Fatal("shortcut ignored JSON query", out)
	}
	out := run("character", "assets", "--all-pages", "--max-pages", "2", "--compact")
	if out != "[{\"item_id\":9223372036854775807},{\"item_id\":9223372036854775806}]\n" {
		t.Fatal("pagination or ID precision changed", out)
	}
}

func TestCharacterShortcutValidationPreventsRequests(t *testing.T) {
	_, d := setupProfiles(t)
	d.client = func(time.Duration) *esi.Client {
		t.Fatal("invalid shortcut invocation reached ESI")
		return nil
	}
	for _, tt := range []struct {
		args []string
		code int
	}{
		{[]string{"skills", "--character", "23456789"}, 4},
		{[]string{"skillqueue"}, 4},
		{[]string{"skills", "character_id=23456789"}, 2},
		{[]string{"skills", "unknown=value"}, 2},
		{[]string{"skills", "--header", "Authorization=synthetic-secret"}, 2},
		{[]string{"skills", "--all-pages"}, 2},
	} {
		var out, diagnostics bytes.Buffer
		root, err := newCommand(&out, &diagnostics, d)
		if err != nil {
			t.Fatal(err)
		}
		root.SetArgs(append([]string{"character"}, tt.args...))
		if err := root.Execute(); ExitCode(err) != tt.code || out.Len() != 0 {
			t.Fatalf("%v: expected exit %d and no stdout: %v %s", tt.args, tt.code, err, out.String())
		}
	}
}

func TestCharacterShortcutParameterCompletion(t *testing.T) {
	isolateConfig(t)
	root, err := New(io.Discard, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	c, _, err := root.Find([]string{"character", "assets"})
	if err != nil {
		t.Fatal(err)
	}
	for _, prefix := range []string{"pa", "query.pa"} {
		choices, directive := c.ValidArgsFunction(c, nil, prefix)
		if len(choices) != 1 || !strings.Contains(choices[0], "page=\tquery integer") || directive != cobra.ShellCompDirectiveNoFileComp {
			t.Fatal("incorrect typed parameter completion", choices, directive)
		}
	}
}
