package names

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"github.com/neoscrib/eve-cli/internal/esi"
	"github.com/neoscrib/eve-cli/internal/spec"
)

// Doer is shared with normal ESI requests, preserving transport safety and cancellation.
type Doer interface {
	Do(context.Context, esi.Request, bool) (esi.Response, error)
}
type Options struct {
	DynamicTTL, StaticTTL                  time.Duration
	Refresh, NoCache                       bool
	Limit, MaxRequests                     int
	CompatibilityDate, Language, UserAgent string
}
type Resolver struct {
	Registry *spec.Registry
	Client   Doer
	Cache    Cache
	Options  Options
	Now      func() time.Time
}
type Report struct {
	Resolved   int  `json:"resolved"`
	Unresolved int  `json:"unresolved"`
	Requests   int  `json:"requests"`
	CacheError bool `json:"cache_error,omitempty"`
}

func categoryMatches(kind, category string) bool {
	if kind == category {
		return supported(kind)
	}
	if kind != "entity" {
		return false
	}
	switch category {
	case "alliance", "character", "constellation", "corporation", "inventory_type", "region", "solar_system", "station", "faction":
		return true
	}
	return false
}

var directRoutes = map[string]struct{ path, param string }{
	"group":        {"/universe/groups/{group_id}", "group_id"},
	"category":     {"/universe/categories/{category_id}", "category_id"},
	"attribute":    {"/dogma/attributes/{attribute_id}", "attribute_id"},
	"effect":       {"/dogma/effects/{effect_id}", "effect_id"},
	"market_group": {"/markets/groups/{market_group_id}", "market_group_id"},
}
var catalogRoutes = map[string]struct{ path, field string }{
	"race":      {"/universe/races", "race_id"},
	"bloodline": {"/universe/bloodlines", "bloodline_id"},
	"ancestry":  {"/universe/ancestries", "ancestry_id"},
}

func (r *Resolver) Resolve(ctx context.Context, keys []Key) (map[Key]string, Report) {
	result := map[Key]string{}
	report := Report{}
	now := time.Now()
	if r.Now != nil {
		now = r.Now()
	}
	seen := map[Key]bool{}
	missing := []Key{}
	for _, k := range keys {
		if !Valid(k) || seen[k] {
			continue
		}
		seen[k] = true
		if !r.Options.NoCache && !r.Options.Refresh {
			if entry, e := r.Cache.Get(k); e == nil {
				ttl := r.Options.DynamicTTL
				if Static(entry.Category) {
					ttl = r.Options.StaticTTL
				}
				if entry.Missing {
					ttl = 15 * time.Minute
				}
				age := now.Sub(entry.FetchedAt)
				if age >= 0 && (ttl == 0 || age < ttl) {
					if !entry.Missing {
						result[k] = entry.Name
					}
					continue
				}
			}
		}
		if len(missing) < r.Options.Limit {
			missing = append(missing, k)
		}
	}
	// Deterministic request order makes limits and refreshes reproducible.
	sort.Slice(missing, func(i, j int) bool {
		if missing[i].Kind != missing[j].Kind {
			return missing[i].Kind < missing[j].Kind
		}
		return missing[i].ID < missing[j].ID
	})
	save := func(k Key, name, category string, absent bool) {
		if !absent {
			result[k] = name
		}
		if !r.Options.NoCache {
			if e := r.Cache.Put(Entry{Key: k, Name: name, Category: category, FetchedAt: now, Missing: absent}); e != nil {
				report.CacheError = true
			}
		}
	}
	request := func(path, method string, paths map[string]string, body []byte) (esi.Response, error) {
		if ctx.Err() != nil {
			return esi.Response{}, ctx.Err()
		}
		if report.Requests >= r.Options.MaxRequests {
			return esi.Response{}, errors.New("lookup request budget exhausted")
		}
		op, _, e := r.Registry.Find(path, method)
		if e != nil {
			return esi.Response{}, e
		}
		if len(op.Security) > 0 {
			return esi.Response{}, errors.New("name lookups must be public")
		}
		req, e := esi.Build(r.Registry, op, paths, nil, body, r.Options.CompatibilityDate)
		if e != nil {
			return esi.Response{}, e
		}
		req.Header.Set("Accept-Language", r.Options.Language)
		req.Header.Set("User-Agent", r.Options.UserAgent)
		report.Requests++
		return r.Client.Do(ctx, req, r.Options.NoCache || r.Options.Refresh)
	}

	public, direct := []Key{}, []Key{}
	for _, k := range missing {
		_, single := directRoutes[k.Kind]
		_, catalog := catalogRoutes[k.Kind]
		if single || catalog {
			direct = append(direct, k)
		} else {
			public = append(public, k)
		}
	}
	// Batch by numeric ID, while retaining domains to reject category mismatches.
	byID := map[string][]Key{}
	ids := []string{}
	for _, k := range public {
		if _, ok := byID[k.ID]; !ok {
			ids = append(ids, k.ID)
		}
		byID[k.ID] = append(byID[k.ID], k)
	}
	var bulk func([]string)
	bulk = func(ids []string) {
		if len(ids) == 0 || ctx.Err() != nil || report.Requests >= r.Options.MaxRequests {
			return
		}
		numbers := make([]json.Number, len(ids))
		for i, id := range ids {
			numbers[i] = json.Number(id)
		}
		body, _ := json.Marshal(numbers)
		resp, e := request("/universe/names", "POST", nil, body)
		if e != nil {
			var api *esi.APIError
			if errors.As(e, &api) && (api.Status == 404 || api.Status == 400) {
				if len(ids) == 1 {
					for _, k := range byID[ids[0]] {
						save(k, "", "", true)
					}
				} else {
					mid := len(ids) / 2
					bulk(ids[:mid])
					bulk(ids[mid:])
				}
			}
			return
		}
		var rows []struct {
			ID       json.Number `json:"id"`
			Name     string      `json:"name"`
			Category string      `json:"category"`
		}
		if json.Unmarshal(resp.Body, &rows) != nil {
			return
		}
		for _, row := range rows {
			if row.Name == "" {
				continue
			}
			for _, k := range byID[row.ID.String()] {
				if categoryMatches(k.Kind, row.Category) {
					save(k, row.Name, row.Category, false)
				}
			}
		}
	}
	// The batch size is derived from the official request schema, with a defensive cap.
	batchSize := 1000
	if op, _, e := r.Registry.Find("/universe/names", "POST"); e == nil {
		if b, e := r.Registry.Resolve(op.Body); e == nil {
			content, _ := b["content"].(map[string]any)
			media, _ := content["application/json"].(map[string]any)
			schema, _ := media["schema"].(map[string]any)
			if s, e := r.Registry.Resolve(schema); e == nil {
				if n, err := strconv.Atoi(fmt.Sprint(s["maxItems"])); err == nil && n > 0 && n < 1000 {
					batchSize = int(n)
				}
			}
		}
	}
	for start := 0; start < len(ids); start += batchSize {
		end := start + batchSize
		if end > len(ids) {
			end = len(ids)
		}
		bulk(ids[start:end])
	}

	catalogs := map[string]bool{}
	for _, k := range direct {
		if route, ok := catalogRoutes[k.Kind]; ok {
			if catalogs[k.Kind] {
				continue
			}
			catalogs[k.Kind] = true
			resp, e := request(route.path, "GET", nil, nil)
			if e != nil {
				continue
			}
			v, e := esi.Decode(resp.Body)
			if e != nil {
				continue
			}
			rows, ok := v.([]any)
			if !ok {
				continue
			}
			wanted := map[string]Key{}
			for _, key := range direct {
				if key.Kind == k.Kind {
					wanted[key.ID] = key
				}
			}
			for _, value := range rows {
				row, ok := value.(map[string]any)
				if !ok {
					continue
				}
				id, ok := row[route.field].(json.Number)
				if !ok {
					continue
				}
				name, _ := row["name"].(string)
				if key, ok := wanted[id.String()]; ok && name != "" {
					save(key, name, k.Kind, false)
				}
			}
			continue
		}
		route := directRoutes[k.Kind]
		resp, e := request(route.path, "GET", map[string]string{route.param: k.ID}, nil)
		if e != nil {
			var api *esi.APIError
			if errors.As(e, &api) && api.Status == 404 {
				save(k, "", "", true)
			}
			continue
		}
		var obj struct {
			Name        string `json:"name"`
			DisplayName string `json:"display_name"`
		}
		if json.Unmarshal(resp.Body, &obj) != nil {
			continue
		}
		name := obj.DisplayName
		if name == "" {
			name = obj.Name
		}
		if name != "" {
			save(k, name, k.Kind, false)
		}
	}
	report.Resolved = len(result)
	report.Unresolved = len(seen) - len(result)
	return result, report
}

// Namespace keeps representations for dates and languages separate without accepting paths.
func Namespace(base, date, language string) (Cache, error) {
	if _, e := time.Parse("2006-01-02", date); e != nil {
		return Cache{}, e
	}
	switch language {
	case "en", "de", "fr", "ja", "ru", "zh", "ko", "es":
	default:
		return Cache{}, fmt.Errorf("unsupported lookup language")
	}
	return Cache{Directory: filepath.Join(base, date, language)}, nil
}
