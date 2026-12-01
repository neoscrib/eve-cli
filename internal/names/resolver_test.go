package names

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/neoscrib/eve-cli/internal/esi"
	"github.com/neoscrib/eve-cli/internal/spec"
)

type doerFunc func(context.Context, esi.Request, bool) (esi.Response, error)

func (f doerFunc) Do(ctx context.Context, r esi.Request, noCache bool) (esi.Response, error) {
	return f(ctx, r, noCache)
}
func resolver(t *testing.T) *Resolver {
	t.Helper()
	registry, e := spec.Bundled()
	if e != nil {
		t.Fatal(e)
	}
	return &Resolver{Registry: registry, Cache: Cache{Directory: t.TempDir()}, Now: func() time.Time { return time.Unix(1800000000, 0) }, Options: Options{DynamicTTL: 24 * time.Hour, Limit: 1000, MaxRequests: 32, CompatibilityDate: spec.CompatibilityDate, Language: "en", UserAgent: "eve/test"}}
}
func response(s string) esi.Response {
	return esi.Response{Status: 200, Header: http.Header{}, Body: []byte(s)}
}
func TestBulkPublicLookupAndPersistentCache(t *testing.T) {
	r := resolver(t)
	calls := 0
	r.Client = doerFunc(func(ctx context.Context, req esi.Request, bypass bool) (esi.Response, error) {
		calls++
		if req.Method != "POST" || req.URL != "https://esi.evetech.net/universe/names" || req.Header.Get("Authorization") != "" || req.Header.Get("X-Compatibility-Date") != spec.CompatibilityDate {
			t.Fatal("unsafe lookup request", req.Method, req.URL)
		}
		var ids []json.Number
		if e := json.Unmarshal(req.Body, &ids); e != nil || len(ids) != 2 {
			t.Fatalf("IDs were not batched/deduplicated: %s", req.Body)
		}
		return response(`[{"id":34,"name":"Tritanium","category":"inventory_type"},{"id":12345678,"name":"Synthetic Corp","category":"corporation"}]`), nil
	})
	keys := []Key{{"inventory_type", "34"}, {"inventory_type", "34"}, {"corporation", "12345678"}}
	got, report := r.Resolve(context.Background(), keys)
	if got[keys[0]] != "Tritanium" || got[keys[2]] != "Synthetic Corp" || report.Resolved != 2 || calls != 1 {
		t.Fatal(got, report, calls)
	} // A fresh resolver still uses the disk cache.
	r2 := resolver(t)
	r2.Cache = r.Cache
	r2.Client = doerFunc(func(context.Context, esi.Request, bool) (esi.Response, error) {
		t.Fatal("persistent cache missed")
		return esi.Response{}, nil
	})
	got, report = r2.Resolve(context.Background(), keys)
	if len(got) != 2 || report.Requests != 0 {
		t.Fatal(got, report)
	}
	info, e := os.Stat(filepath.Join(r.Cache.Directory, "inventory_type", "34.json"))
	if e != nil {
		t.Fatal(e)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatal(info.Mode())
	}
}
func TestTTLAndRefreshPolicy(t *testing.T) {
	for _, tt := range []struct {
		name, kind       string
		age              time.Duration
		ttl              time.Duration
		refresh, noCache bool
		wantRequest      bool
	}{{"static indefinite", "inventory_type", 365 * 24 * time.Hour, 24 * time.Hour, false, false, false}, {"dynamic fresh", "corporation", time.Hour, 24 * time.Hour, false, false, false}, {"dynamic expired", "corporation", 25 * time.Hour, 24 * time.Hour, false, false, true}, {"dynamic indefinite", "corporation", 365 * 24 * time.Hour, 0, false, false, false}, {"explicit refresh", "inventory_type", time.Hour, 24 * time.Hour, true, false, true}, {"no cache", "corporation", time.Hour, 24 * time.Hour, false, true, true}} {
		t.Run(tt.name, func(t *testing.T) {
			r := resolver(t)
			key := Key{tt.kind, "34"}
			r.Options.DynamicTTL = tt.ttl
			r.Options.Refresh = tt.refresh
			r.Options.NoCache = tt.noCache
			if e := r.Cache.Put(Entry{Key: key, Name: "Old", Category: tt.kind, FetchedAt: r.Now().Add(-tt.age)}); e != nil {
				t.Fatal(e)
			}
			calls := 0
			r.Client = doerFunc(func(_ context.Context, _ esi.Request, bypass bool) (esi.Response, error) {
				calls++
				if (tt.refresh || tt.noCache) && !bypass {
					t.Fatal("HTTP cache was not bypassed")
				}
				b, _ := json.Marshal([]map[string]any{{"id": 34, "name": "New", "category": tt.kind}})
				return esi.Response{Status: 200, Body: b}, nil
			})
			got, _ := r.Resolve(context.Background(), []Key{key})
			if (calls > 0) != tt.wantRequest {
				t.Fatal(calls)
			}
			want := "Old"
			if tt.wantRequest {
				want = "New"
			}
			if got[key] != want {
				t.Fatal(got)
			}
			entry, e := r.Cache.Get(key)
			if e != nil {
				t.Fatal(e)
			}
			wantStored := want
			if tt.noCache {
				wantStored = "Old"
			}
			if entry.Name != wantStored {
				t.Fatal("no-cache modified disk", entry)
			}
		})
	}
}
func TestCategoryIsolationAndGroups(t *testing.T) {
	r := resolver(t)
	r.Client = doerFunc(func(_ context.Context, req esi.Request, _ bool) (esi.Response, error) {
		u, _ := url.Parse(req.URL)
		if req.Method == "GET" {
			if u.Path != "/universe/groups/34" {
				t.Fatal(req.URL)
			}
			return response(`{"name":"Synthetic Group"}`), nil
		}
		return response(`[{"id":34,"name":"Tritanium","category":"inventory_type"}]`), nil
	})
	keys := []Key{{"inventory_type", "34"}, {"character", "34"}, {"group", "34"}}
	got, report := r.Resolve(context.Background(), keys)
	if got[keys[0]] != "Tritanium" || got[keys[2]] != "Synthetic Group" || got[keys[1]] != "" || report.Unresolved != 1 {
		t.Fatal(got, report)
	}
}
func TestInvalidIDsDoNotPoisonBatch(t *testing.T) {
	r := resolver(t)
	r.Client = doerFunc(func(_ context.Context, req esi.Request, _ bool) (esi.Response, error) {
		var ids []json.Number
		json.Unmarshal(req.Body, &ids)
		for _, id := range ids {
			if id == "99999999" {
				return esi.Response{}, &esi.APIError{Status: 404}
			}
		}
		return response(`[{"id":34,"name":"Tritanium","category":"inventory_type"}]`), nil
	})
	valid, invalid := Key{"inventory_type", "34"}, Key{"entity", "99999999"}
	got, report := r.Resolve(context.Background(), []Key{valid, invalid})
	if got[valid] != "Tritanium" || report.Requests != 3 || report.Unresolved != 1 {
		t.Fatal(got, report)
	}
	entry, e := r.Cache.Get(invalid)
	if e != nil || !entry.Missing {
		t.Fatal(entry, e)
	}
	_, report = r.Resolve(context.Background(), []Key{invalid})
	if report.Requests != 0 {
		t.Fatal("negative cache missed")
	}
	r.Now = func() time.Time { return entry.FetchedAt.Add(16 * time.Minute) }
	_, report = r.Resolve(context.Background(), []Key{invalid})
	if report.Requests != 1 {
		t.Fatal("negative cache never expired")
	}
}
func TestLookupBoundsAndFailureFallback(t *testing.T) {
	r := resolver(t)
	r.Options.Limit = 2
	r.Options.MaxRequests = 1
	calls := 0
	r.Client = doerFunc(func(context.Context, esi.Request, bool) (esi.Response, error) {
		calls++
		return esi.Response{}, &esi.APIError{Status: 404}
	})
	keys := []Key{{"entity", "1"}, {"entity", "2"}, {"entity", "3"}}
	_, report := r.Resolve(context.Background(), keys)
	if calls != 1 || report.Unresolved != 3 {
		t.Fatal(report, calls)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, report = r.Resolve(ctx, keys)
	if report.Requests != 0 {
		t.Fatal("cancelled lookup sent requests")
	}
	r.Options.Limit = 0
	r.Client = doerFunc(func(context.Context, esi.Request, bool) (esi.Response, error) {
		t.Fatal("cache-only performed lookup")
		return esi.Response{}, nil
	})
	r.Resolve(context.Background(), keys)
}
func TestCacheKeysAndConcurrentWrites(t *testing.T) {
	c := Cache{Directory: t.TempDir()}
	keys, e := c.Keys(10)
	if e != nil || len(keys) != 0 {
		t.Fatal(keys, e)
	}
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if e := c.Put(Entry{Key: Key{"inventory_type", "34"}, Name: "Tritanium", Category: "inventory_type", FetchedAt: time.Now()}); e != nil {
				t.Error(e)
			}
		})
	}
	wg.Wait()
	entry, e := c.Get(Key{"inventory_type", "34"})
	if e != nil || entry.Name != "Tritanium" {
		t.Fatal(entry, e)
	}
	keys, e = c.Keys(10)
	if e != nil || len(keys) != 1 {
		t.Fatal(keys, e)
	}
	if _, e = c.Keys(0); e == nil {
		t.Fatal("refresh bound ignored")
	}
	if _, e = c.path(Key{"../escape", "34"}); e == nil {
		t.Fatal("path traversal accepted")
	}
	if _, e = c.path(Key{"entity", "../34"}); e == nil {
		t.Fatal("ID traversal accepted")
	}
	os.WriteFile(filepath.Join(c.Directory, "inventory_type", "34.json"), []byte(`invalid`), 0600)
	if _, e = c.Get(Key{"inventory_type", "34"}); e == nil {
		t.Fatal("corrupt cache accepted")
	}
}
func TestFieldRecognition(t *testing.T) {
	for _, tt := range []struct {
		field, value, kind string
		row                map[string]any
	}{{"type_id", "34", "inventory_type", nil}, {"ship_type_id", "34", "inventory_type", nil}, {"skill_id", "34", "inventory_type", nil}, {"corporation_id", "12345678", "corporation", nil}, {"item_id", "34", "", nil}, {"order_id", "34", "", nil}, {"location_id", "34", "", map[string]any{"location_type": "item"}}, {"location_id", "30000142", "solar_system", map[string]any{"location_type": "solar_system"}}, {"type_id", "9223372036854775807", "inventory_type", nil}, {"type_id", "3.4", "", nil}} {
		key, ok := FieldKey(tt.field, json.Number(tt.value), tt.row)
		if ok != (tt.kind != "") || ok && key.Kind != tt.kind {
			t.Fatalf("%s: %+v %v", tt.field, key, ok)
		}
	}
}
func TestNamespaceValidation(t *testing.T) {
	if _, e := Namespace(t.TempDir(), "../bad", "en"); e == nil {
		t.Fatal("bad date")
	}
	if _, e := Namespace(t.TempDir(), spec.CompatibilityDate, "../bad"); e == nil {
		t.Fatal("bad language")
	}
	c, e := Namespace(filepath.Join(t.TempDir(), "absent"), spec.CompatibilityDate, "en")
	if e != nil {
		t.Fatal(e)
	}
	if keys, e := c.Keys(10); e != nil || len(keys) != 0 {
		t.Fatal(keys, e)
	}
}
func TestFailedLookupKeepsStaleEntryOnDisk(t *testing.T) {
	r := resolver(t)
	r.Options.Refresh = true
	k := Key{"corporation", "12345678"}
	r.Cache.Put(Entry{Key: k, Name: "Old Corp", Category: "corporation", FetchedAt: r.Now().Add(-48 * time.Hour)})
	r.Client = doerFunc(func(context.Context, esi.Request, bool) (esi.Response, error) {
		return esi.Response{}, errors.New("offline")
	})
	got, report := r.Resolve(context.Background(), []Key{k})
	if len(got) != 0 || report.Unresolved != 1 {
		t.Fatal(got, report)
	}
	entry, e := r.Cache.Get(k)
	if e != nil || entry.Name != "Old Corp" {
		t.Fatal(entry, e)
	}
}

func TestAdditionalStaticNamesAndCatalogBatching(t *testing.T) {
	r := resolver(t)
	calls := map[string]int{}
	r.Client = doerFunc(func(_ context.Context, req esi.Request, _ bool) (esi.Response, error) {
		u, _ := url.Parse(req.URL)
		calls[u.Path]++
		switch u.Path {
		case "/dogma/attributes/20":
			return response(`{"name":"internalAttribute","display_name":"Friendly Attribute"}`), nil
		case "/dogma/effects/30":
			return response(`{"name":"Synthetic Effect"}`), nil
		case "/markets/groups/40":
			return response(`{"name":"Synthetic Market Group"}`), nil
		case "/universe/races":
			return response(`[{"race_id":1,"name":"Race One"},{"race_id":2,"name":"Race Two"}]`), nil
		case "/universe/bloodlines":
			return response(`[{"bloodline_id":3,"name":"Synthetic Bloodline"}]`), nil
		case "/universe/ancestries":
			return response(`[{"ancestry_id":4,"name":"Synthetic Ancestry"}]`), nil
		default:
			t.Fatal(req.URL)
			return esi.Response{}, nil
		}
	})
	keys := []Key{{"attribute", "20"}, {"effect", "30"}, {"market_group", "40"}, {"race", "1"}, {"race", "2"}, {"bloodline", "3"}, {"ancestry", "4"}}
	got, report := r.Resolve(context.Background(), keys)
	if len(got) != len(keys) || report.Unresolved != 0 || calls["/universe/races"] != 1 || got[Key{"attribute", "20"}] != "Friendly Attribute" {
		t.Fatal(got, report, calls)
	}
	for _, key := range keys {
		if !Static(key.Kind) {
			t.Fatal("incorrect TTL category", key)
		}
	}
}

func TestStandingsFromIDUsesFromType(t *testing.T) {
	for _, tt := range []struct{ fromType, kind string }{{"agent", "character"}, {"npc_corp", "corporation"}, {"faction", "faction"}, {"unknown", ""}, {"", ""}} {
		key, ok := FieldKey("from_id", json.Number("12345678"), map[string]any{"from_type": tt.fromType})
		if ok != (tt.kind != "") || ok && key.Kind != tt.kind {
			t.Fatalf("%s: %+v %v", tt.fromType, key, ok)
		}
	}
	if _, ok := FieldKey("from_id", json.Number("12345678"), nil); ok {
		t.Fatal("untyped from_id was guessed")
	}
}
