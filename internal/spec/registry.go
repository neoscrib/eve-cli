// Package spec loads the official bundled OpenAPI 3.1 contract.
package spec

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
)

//go:embed openapi.json
var files embed.FS

const CompatibilityDate = "2026-08-18"
const Source = "https://esi.evetech.net/meta/openapi.json?compatibility_date=" + CompatibilityDate

type Object = map[string]any
type Parameter struct {
	Name        string `json:"name"`
	In          string `json:"in"`
	Required    bool   `json:"required"`
	Description string `json:"description"`
	Schema      Object `json:"schema"`
	Style       string `json:"style,omitempty"`
	Explode     *bool  `json:"explode,omitempty"`
}
type Operation struct {
	ID          string                `json:"operationId"`
	Method      string                `json:"method"`
	Path        string                `json:"path"`
	Summary     string                `json:"summary"`
	Description string                `json:"description,omitempty"`
	Parameters  []Parameter           `json:"parameters"`
	Body        Object                `json:"requestBody,omitempty"`
	Security    []map[string][]string `json:"security,omitempty"`
	Responses   Object                `json:"responses"`
	RateLimit   *RateLimit            `json:"x-rate-limit,omitempty"`
}

type RateLimit struct {
	Group     string `json:"group"`
	Window    string `json:"window-size"`
	MaxTokens int64  `json:"max-tokens"`
}

// Registry documents and schemas are immutable after loading. Load a new registry
// when updating the specification. Validation caches belong to that registry.
type Registry struct {
	validation validationCache
	Document   Object
	Operations []Operation
}

func Bundled() (*Registry, error) {
	b, e := files.ReadFile("openapi.json")
	if e != nil {
		return nil, e
	}
	return Load(b)
}
func Load(b []byte) (*Registry, error) {
	r := &Registry{}
	if e := decodeJSON(b, &r.Document); e != nil {
		return nil, e
	}
	if !strings.HasPrefix(String(r.Document, "openapi"), "3.") {
		return nil, fmt.Errorf("expected OpenAPI 3")
	}
	paths, _ := r.Document["paths"].(map[string]any)
	if len(paths) == 0 {
		return nil, fmt.Errorf("specification contains no paths")
	}
	for path, item := range paths {
		pi, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("invalid path item %s", path)
		}
		if !strings.HasPrefix(path, "/") || strings.ContainsAny(path, "?#") {
			return nil, fmt.Errorf("invalid operation path %s", path)
		}
		for method, v := range pi {
			if method != "get" && method != "post" && method != "put" && method != "delete" && method != "patch" {
				continue
			}
			obj, ok := v.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("invalid operation %s %s", method, path)
			}
			data, _ := json.Marshal(v)
			var op Operation
			if e := decodeJSON(data, &op); e != nil {
				return nil, e
			}
			if op.ID == "" {
				return nil, fmt.Errorf("operation is missing operationId: %s %s", method, path)
			}
			op.Method = strings.ToUpper(method)
			op.Path = path
			var params []any
			if p, ok := pi["parameters"].([]any); ok {
				params = append(params, p...)
			}
			if p, ok := obj["parameters"].([]any); ok {
				params = append(params, p...)
			}
			op.Parameters = nil
			for _, p := range params {
				pm, ok := p.(map[string]any)
				if !ok {
					return nil, fmt.Errorf("invalid parameter in %s", op.ID)
				}
				resolved, e := r.Resolve(pm)
				if e != nil {
					return nil, e
				}
				b, _ := json.Marshal(resolved)
				var par Parameter
				if e = decodeJSON(b, &par); e != nil {
					return nil, e
				}
				op.Parameters = append(op.Parameters, par)
			}
			r.Operations = append(r.Operations, op)
		}
	}
	if len(r.Operations) == 0 {
		return nil, fmt.Errorf("specification contains no supported operations")
	}
	seen := map[string]bool{}
	for _, op := range r.Operations {
		if seen[op.ID] {
			return nil, fmt.Errorf("duplicate operation ID %s", op.ID)
		}
		seen[op.ID] = true
	}
	sort.Slice(r.Operations, func(i, j int) bool { return r.Operations[i].ID < r.Operations[j].ID })
	return r, nil
}
func String(m Object, k string) string { s, _ := m[k].(string); return s }
func (r *Registry) Resolve(m Object) (Object, error) {
	for i := 0; i < 32; i++ {
		ref := String(m, "$ref")
		if ref == "" {
			return m, nil
		}
		if !strings.HasPrefix(ref, "#/") {
			return nil, fmt.Errorf("external reference unsupported: %s", ref)
		}
		var v any = r.Document
		for _, key := range strings.Split(ref[2:], "/") {
			obj, ok := v.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("invalid reference %s", ref)
			}
			v = obj[strings.ReplaceAll(strings.ReplaceAll(key, "~1", "/"), "~0", "~")]
		}
		var ok bool
		m, ok = v.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("unresolved reference %s", ref)
		}
	}
	return nil, fmt.Errorf("reference cycle")
}
func (r *Registry) Find(selector, method string) (Operation, map[string]string, error) {
	var exact []Operation
	for _, op := range r.Operations {
		if (method == "" || op.Method == strings.ToUpper(method)) && op.Path == strings.TrimRight(selector, "/") {
			exact = append(exact, op)
		}
	}
	if len(exact) == 1 {
		return exact[0], map[string]string{}, nil
	}
	if len(exact) > 1 {
		return Operation{}, nil, fmt.Errorf("ambiguous path %q; specify an operation ID or HTTP method", selector)
	}
	var matches []Operation
	var values []map[string]string
	for _, op := range r.Operations {
		if method != "" && op.Method != strings.ToUpper(method) {
			continue
		}
		if selector == op.ID || selector == op.Method+" "+op.Path {
			return op, map[string]string{}, nil
		}
		a, b := strings.Split(strings.Trim(selector, "/"), "/"), strings.Split(strings.Trim(op.Path, "/"), "/")
		if len(a) != len(b) {
			continue
		}
		params := map[string]string{}
		match := true
		for i, part := range b {
			if strings.HasPrefix(part, "{") {
				if a[i] != part {
					params[strings.Trim(part, "{}")] = a[i]
				}
			} else if a[i] != part {
				match = false
				break
			}
		}
		if match {
			matches = append(matches, op)
			values = append(values, params)
		}
	}
	if len(matches) == 1 {
		return matches[0], values[0], nil
	}
	if len(matches) > 1 {
		return Operation{}, nil, fmt.Errorf("ambiguous path %q; specify an operation ID or HTTP method", selector)
	}
	return Operation{}, nil, fmt.Errorf("unknown operation %q; use eve api list", selector)
}

// Decode schema numbers exactly, including bounds above 2^53.
func decodeJSON(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return fmt.Errorf("specification must contain exactly one JSON value")
	}
	return nil
}
