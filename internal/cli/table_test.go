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

	"github.com/neoscrib/eve-cli/internal/esi"
	"github.com/neoscrib/eve-cli/internal/names"
	"github.com/neoscrib/eve-cli/internal/spec"
)

func TestAPITableResolvesNamesAndCachesAcrossCommands(t *testing.T) {
	isolateConfig(t)
	lookups := 0
	apiCalls := 0
	d := dependencies{client: func(time.Duration) *esi.Client {
		client := esi.New(time.Second)
		client.HTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			body := `[{"type_id":34,"location_id":60003760,"order_id":9223372036854775807}]`
			if r.URL.Path == "/universe/names" {
				lookups++
				if r.Method != "POST" || r.Header.Get("Authorization") != "" {
					t.Fatal("lookup leaked credentials")
				}
				body = `[{"id":34,"name":"Tritanium","category":"inventory_type"},{"id":60003760,"name":"Synthetic Station","category":"station"}]`
			} else {
				apiCalls++
			}
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})
		return client
	}}
	run := func(extra ...string) (string, string) {
		t.Helper()
		var out, diagnostics bytes.Buffer
		c, e := newCommand(&out, &diagnostics, d)
		if e != nil {
			t.Fatal(e)
		}
		args := []string{"api", "get", "/markets/10000002/orders", "order_type=sell", "--output", "table"}
		c.SetArgs(append(args, extra...))
		if e = c.Execute(); e != nil {
			t.Fatal(e)
		}
		return out.String(), diagnostics.String()
	}
	for range 2 {
		out, diagnostics := run()
		for _, want := range []string{"Type ID", "Tritanium (34)", "Synthetic Station (60003760)", "9223372036854775807"} {
			if !strings.Contains(out, want) {
				t.Fatalf("missing %s: %s", want, out)
			}
		}
		if diagnostics != "" {
			t.Fatal(diagnostics)
		}
	}
	if lookups != 1 || apiCalls != 2 {
		t.Fatal("persistent cache failed", lookups, apiCalls)
	}
	markdown, _ := run("--output", "md")
	if !strings.Contains(markdown, "| ---") || !strings.Contains(markdown, "Tritanium (34)") || lookups != 1 {
		t.Fatal("Markdown enrichment failed", markdown)
	}
	out, _ := run("--resolve-ids=false")
	if strings.Contains(out, "Tritanium") || lookups != 1 {
		t.Fatal("resolution opt-out failed")
	}
	out, _ = run("--output", "json")
	if !json.Valid([]byte(out)) || strings.Contains(out, "Tritanium") || lookups != 1 {
		t.Fatal("JSON performed enrichment", out)
	}
	run("--refresh-names")
	if lookups != 2 {
		t.Fatal("explicit refresh ignored")
	}
	run("--no-cache")
	if lookups != 3 {
		t.Fatal("no-cache did not bypass name cache")
	}
	out, _ = run("--lookup-limit", "0")
	if !strings.Contains(out, "Tritanium (34)") || lookups != 3 {
		t.Fatal("cache-only failed")
	}
}
func TestTableLookupFailureIsBestEffort(t *testing.T) {
	isolateConfig(t)
	d := dependencies{client: func(time.Duration) *esi.Client {
		client := esi.New(time.Second)
		client.HTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			status := 200
			body := `[{"type_id":34}]`
			if r.URL.Path == "/universe/names" {
				status = 403
				body = `{"error":"unavailable"}`
			}
			return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})
		return client
	}}
	var out, diagnostics bytes.Buffer
	c, _ := newCommand(&out, &diagnostics, d)
	c.SetArgs([]string{"api", "get", "/markets/10000002/orders", "order_type=sell", "--output", "table"})
	if e := c.Execute(); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(out.String(), "34") || !strings.Contains(diagnostics.String(), "leaving them numeric") {
		t.Fatal(out.String(), diagnostics.String())
	}
}
func TestPaginatedTableResolvesAfterCollectingPages(t *testing.T) {
	isolateConfig(t)
	order := []string{}
	d := dependencies{client: func(time.Duration) *esi.Client {
		client := esi.New(time.Second)
		client.HTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			body := `[{"type_id":34}]`
			headers := http.Header{"X-Pages": {"2"}}
			if r.URL.Path == "/universe/names" {
				order = append(order, "lookup")
				body = `[{"id":34,"name":"Tritanium","category":"inventory_type"}]`
			} else {
				page := r.URL.Query().Get("page")
				if page == "" {
					page = "1"
				}
				order = append(order, page)
			}
			return &http.Response{StatusCode: 200, Header: headers, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})
		return client
	}}
	var out bytes.Buffer
	c, _ := newCommand(&out, &out, d)
	c.SetArgs([]string{"api", "get", "/markets/10000002/orders", "order_type=sell", "--output", "table", "--all-pages"})
	if e := c.Execute(); e != nil {
		t.Fatal(e)
	}
	if strings.Join(order, ",") != "1,2,lookup" || strings.Count(out.String(), "Tritanium (34)") != 2 {
		t.Fatal(order, out.String())
	}
}
func TestNameCacheRefreshAndClear(t *testing.T) {
	isolateConfig(t)
	root, e := names.Directory()
	if e != nil {
		t.Fatal(e)
	}
	cache, e := names.Namespace(root, spec.CompatibilityDate, "en")
	if e != nil {
		t.Fatal(e)
	}
	key := names.Key{Kind: "corporation", ID: "12345678"}
	if e = cache.Put(names.Entry{Key: key, Name: "Old Corp", Category: "corporation", FetchedAt: time.Now()}); e != nil {
		t.Fatal(e)
	}
	calls := 0
	d := dependencies{client: func(time.Duration) *esi.Client {
		client := esi.New(time.Second)
		client.HTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.Header.Get("Authorization") != "" {
				t.Fatal("credential leakage")
			}
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`[{"id":12345678,"name":"New Corp","category":"corporation"}]`)), Request: r}, nil
		})
		return client
	}}
	var out bytes.Buffer
	c, _ := newCommand(&out, &out, d)
	c.SetArgs([]string{"cache", "names", "refresh"})
	if e = c.Execute(); e != nil {
		t.Fatal(e)
	}
	entry, e := cache.Get(key)
	if e != nil || entry.Name != "New Corp" || calls != 1 {
		t.Fatal(entry, e, calls)
	}
	if !json.Valid(out.Bytes()) {
		t.Fatal(out.String())
	}
	c, _ = newCommand(&out, &out, d)
	c.SetArgs([]string{"cache", "names", "clear"})
	if e = c.Execute(); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(root); !os.IsNotExist(e) {
		t.Fatal("cache survived clear", e)
	}
}
func TestPrivateTableLookupsNeverUseBearer(t *testing.T) {
	_, d := setupProfiles(t)
	d.client = func(time.Duration) *esi.Client {
		client := esi.New(time.Second)
		client.HTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			body := `{"skills":[{"skill_id":34,"trained_skill_level":5}],"total_sp":100}`
			if r.URL.Path == "/universe/names" {
				if r.Header.Get("Authorization") != "" {
					t.Fatal("private token sent to names endpoint")
				}
				body = `[{"id":34,"name":"Synthetic Skill","category":"inventory_type"}]`
			} else if r.Header.Get("Authorization") == "" {
				t.Fatal("protected API missing credentials")
			}
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})
		return client
	}
	var out bytes.Buffer
	c, _ := newCommand(&out, &out, d)
	c.SetArgs([]string{"api", "call", "GetCharactersCharacterIdSkills", "--output", "table"})
	if e := c.Execute(); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(out.String(), "Synthetic Skill (34)") {
		t.Fatal(out.String())
	}
	root, _ := names.Directory()
	filepath.WalkDir(root, func(path string, d os.DirEntry, e error) error {
		if e == nil && !d.IsDir() {
			b, _ := os.ReadFile(path)
			if strings.Contains(string(b), "fixture-") {
				t.Fatal("credentials saved in public cache")
			}
		}
		return nil
	})
}
func TestTableOptionValidation(t *testing.T) {
	isolateConfig(t)
	for _, args := range [][]string{{"--name-cache-ttl", "-1h"}, {"--static-name-cache-ttl", "-1h"}, {"--lookup-limit", "10001"}, {"--lookup-timeout", "0s"}} {
		var out bytes.Buffer
		c, _ := New(&out, &out)
		c.SetArgs(append([]string{"api", "get", "/status", "--dry-run"}, args...))
		if e := c.Execute(); e == nil {
			t.Fatal(args)
		}
	}
	for _, args := range [][]string{{"config", "set", "name_cache_ttl", "2h"}, {"config", "set", "static_name_cache_ttl", "0"}, {"config", "set", "resolve_ids", "false"}} {
		if _, _, e := execute(t, args...); e != nil {
			t.Fatal(e)
		}
	}
}
func TestTableCancellationIsAnError(t *testing.T) {
	isolateConfig(t)
	r, _ := spec.Bundled()
	op, _, _ := r.Find("/status", "GET")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out bytes.Buffer
	c, _ := New(&out, &out)
	c.SetContext(ctx)
	o := &options{format: "table", resolveIDs: true, date: spec.CompatibilityDate, lookupLimit: 1000, lookupTimeout: time.Second}
	e := writeAPIResponse(c, []byte(`[{"type_id":34}]`), r, op, o, esi.New(time.Second), esi.Request{Header: http.Header{}})
	if e != context.Canceled || out.Len() != 0 {
		t.Fatal(out.String(), e)
	}
}
