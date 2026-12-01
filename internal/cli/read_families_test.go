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

func TestEveryReadFamilyShortcutMatchesItsOperation(t *testing.T) {
	isolateConfig(t)
	r, err := spec.Bundled()
	if err != nil {
		t.Fatal(err)
	}
	root, err := New(io.Discard, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	families := map[string]string{"corporations": "corporation", "markets": "market", "universe": "universe"}
	checked := map[string]int{}
	for _, op := range r.Operations {
		parts := strings.Split(strings.Trim(op.Path, "/"), "/")
		family, ok := families[parts[0]]
		if !ok || op.Method != "GET" {
			continue
		}
		commandPath := []string{family}
		for _, part := range parts[1:] {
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
				t.Fatalf("operation missing or mapped incorrectly: %v: %v", commandPath, err)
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
			for _, p := range op.Parameters {
				if (p.In == "path" || p.In == "query") && !strings.Contains(c.Long, p.Name+" (") {
					t.Fatalf("help omits parameter %s", p.Name)
				}
			}
			example := strings.Fields(c.Example)
			params := example[len(commandPath)+1:]
			extra := []string{"--character", "12345678", "--dry-run", "--output", "json"}
			alias, diagnostics, err := execute(t, append(append([]string{}, example[1:]...), extra...)...)
			if err != nil || diagnostics != "" {
				t.Fatalf("help example failed: %s: %v %s", c.Example, err, diagnostics)
			}
			generic := append([]string{"api", "call", op.ID}, params...)
			want, _, err := execute(t, append(generic, extra...)...)
			if err != nil || alias != want {
				t.Fatalf("shortcut changed request: %v\n%s\n%s", err, alias, want)
			}
			var req esi.Request
			if err := json.Unmarshal([]byte(alias), &req); err != nil {
				t.Fatal(err)
			}
			if req.Method != "GET" || req.Header.Get("Authorization") != "" {
				t.Fatal("unsafe request preview", req)
			}
		})
		checked[family]++
	}
	for _, family := range families {
		if checked[family] == 0 {
			t.Fatalf("no %s operations checked", family)
		}
	}
}

func TestReadFamilyDiscoveryRejectsWritesAndCollisions(t *testing.T) {
	r := &spec.Registry{Operations: []spec.Operation{
		{ID: "Catalog", Method: "GET", Path: "/universe/types"},
		{ID: "Detail", Method: "GET", Path: "/universe/types/{type_id}"},
		{ID: "Write", Method: "POST", Path: "/universe/names"},
		{ID: "CollisionA", Method: "GET", Path: "/markets/{region_id}/new_item"},
		{ID: "CollisionB", Method: "GET", Path: "/markets/{region_id}/new-item"},
		{ID: "Future", Method: "GET", Path: "/markets/{region_id}/future-resource"},
	}}
	root := &cobra.Command{Use: "eve"}
	addReadFamilies(root, r, &options{})
	if len(root.Commands()) != 2 {
		t.Fatal("empty corporation family was registered")
	}
	universe := directChild(root, "universe")
	types := directChild(universe, "types")
	if types == nil || types.RunE == nil || directChild(types, "get") == nil || !strings.Contains(types.Long, "Catalog") || !strings.Contains(directChild(types, "get").Long, "Detail") {
		t.Fatal("catalog/detail routes collided")
	}
	market := directChild(root, "market")
	if len(market.Commands()) != 1 || market.Commands()[0].Name() != "future-resource" || directChild(universe, "names") != nil {
		t.Fatal("write, ambiguous, or newly discovered routes mishandled")
	}
}

func TestReadFamiliesPublicRequestsNeverAttachProfileTokens(t *testing.T) {
	_, d := setupProfiles(t)
	calls := 0
	d.client = func(time.Duration) *esi.Client {
		c := esi.New(time.Second)
		c.HTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.Method != "GET" || r.Header.Get("Authorization") != "" {
				t.Fatal("public shortcut leaked authentication")
			}
			if r.URL.Path == "/markets/10000002/orders" && (r.URL.Query().Get("order_type") != "sell" || r.URL.Query().Get("type_id") != "34") {
				t.Fatal("market arguments changed", r.URL)
			}
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`[9223372036854775807]`)), Request: r}, nil
		})
		return c
	}
	for _, args := range [][]string{
		{"market", "orders", "region_id=10000002", "order_type=sell", "type_id=34"},
		{"corporation", "get", "corporation_id=1000033"},
		{"universe", "types"},
		{"universe", "types", "get", "type_id=34"},
	} {
		var out, diagnostics bytes.Buffer
		root, err := newCommand(&out, &diagnostics, d)
		if err != nil {
			t.Fatal(err)
		}
		root.SetArgs(args)
		if err := root.Execute(); err != nil || !strings.Contains(out.String(), "9223372036854775807") || diagnostics.Len() != 0 {
			t.Fatalf("%v: %v %s", args, err, diagnostics.String())
		}
	}
	if calls != 4 {
		t.Fatal("unexpected request count", calls)
	}
}

func TestReadFamiliesRequireExplicitIDsAndUseSelectedAuthentication(t *testing.T) {
	m, d := setupProfiles(t)
	r, err := spec.Bundled()
	if err != nil {
		t.Fatal(err)
	}
	var scopes []string
	for _, path := range []string{"/corporations/{corporation_id}/assets", "/corporations/{corporation_id}/projects/{project_id}/contribution/{character_id}", "/universe/structures/{structure_id}"} {
		op, _, err := r.Find(path, "GET")
		if err != nil {
			t.Fatal(err)
		}
		for _, requirement := range op.Security {
			scopes = append(scopes, requirement["OAuth2"]...)
		}
	}
	expiry := time.Now().Add(time.Hour)
	if err := m.SaveLogin(context.Background(), auth.Identity{ID: "12345678", Name: "Synthetic Pilot", Scopes: scopes, Expires: expiry}, "synthetic-client", &oauth2.Token{AccessToken: "fixture-access", RefreshToken: "fixture-refresh", Expiry: expiry}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	d.client = func(time.Duration) *esi.Client {
		c := esi.New(time.Second)
		c.HTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.Header.Get("Authorization") != "Bearer fixture-access" || r.Method != "GET" {
				t.Fatal("incorrect authorizing character")
			}
			body := `[{"item_id":9223372036854775807}]`
			header := http.Header{}
			if strings.HasSuffix(r.URL.Path, "/assets") {
				if r.URL.Path != "/corporations/987654321/assets" {
					t.Fatal("corporation ID was inferred or replaced", r.URL.Path)
				}
				header.Set("X-Pages", "2")
				if r.URL.Query().Get("page") == "2" {
					body = `[{"item_id":9223372036854775806}]`
				}
			} else if r.URL.Path != "/corporations/987654321/projects/00000000-0000-4000-8000-000000000000/contribution/23456789" {
				t.Fatal("explicit corporate path ID changed", r.URL.Path)
			}
			return &http.Response{StatusCode: 200, Header: header, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})
		return c
	}
	for _, tt := range []struct {
		args []string
		code int
	}{
		{[]string{"corporation", "assets"}, 2},
		{[]string{"corporation", "assets", "corporation_id=987654321", "--character", "23456789"}, 4},
		{[]string{"universe", "structures", "get"}, 2},
		{[]string{"corporation", "projects", "contribution", "get", "corporation_id=987654321", "project_id=00000000-0000-4000-8000-000000000000"}, 2},
	} {
		var out, diagnostics bytes.Buffer
		root, _ := newCommand(&out, &diagnostics, d)
		root.SetArgs(tt.args)
		if err := root.Execute(); ExitCode(err) != tt.code || out.Len() != 0 || calls != 0 {
			t.Fatalf("%v: expected exit %d without a request: %v", tt.args, tt.code, err)
		}
	}
	for _, args := range [][]string{
		{"corporation", "assets", "corporation_id=987654321", "--all-pages", "--max-pages", "2"},
		{"corporation", "projects", "contribution", "get", "corporation_id=987654321", "project_id=00000000-0000-4000-8000-000000000000", "character_id=23456789"},
	} {
		var out, diagnostics bytes.Buffer
		root, _ := newCommand(&out, &diagnostics, d)
		root.SetArgs(args)
		if err := root.Execute(); err != nil || !json.Valid(out.Bytes()) {
			t.Fatalf("%v: %v", args, err)
		}
		if args[1] == "assets" && !strings.Contains(out.String(), "9223372036854775806") {
			t.Fatal("corporation asset pagination failed", out.String())
		}
	}
	if calls != 3 {
		t.Fatal("unexpected authenticated request count", calls)
	}
}

func TestReadFamilyParameterValidationAndEncoding(t *testing.T) {
	isolateConfig(t)
	for _, args := range [][]string{
		{"market", "orders", "order_type=sell"},
		{"market", "orders", "region_id=10000002", "order_type=invalid"},
		{"market", "prices", "region_id=10000002"},
		{"universe", "types", "get", "type_id=not-an-integer"},
	} {
		out, _, err := execute(t, append(args, "--dry-run")...)
		if ExitCode(err) != 2 || out != "" {
			t.Fatalf("%v accepted invalid parameters: %v", args, err)
		}
	}
	out, _, err := execute(t, "market", "orders", "path.region_id=10000002", "query.order_type=sell", "--header", "X-Example=a=b & c", "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	var req esi.Request
	if err := json.Unmarshal([]byte(out), &req); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(req.URL)
	if err != nil || u.Path != "/markets/10000002/orders" || u.Query().Get("order_type") != "sell" || req.Header.Get("X-Example") != "a=b & c" {
		t.Fatal("namespaced parameters or first-equals header parsing changed", req)
	}
}
