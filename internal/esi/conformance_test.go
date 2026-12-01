package esi

import (
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/neoscrib/eve-cli/internal/spec"
)

// Every operation must successfully build; a missing-argument error is never
// accepted as evidence that a dispatcher supports an operation.
func TestEveryBundledOperationBuildsValidRequests(t *testing.T) {
	r := registry(t)
	for _, op := range r.Operations {
		t.Run(op.ID, func(t *testing.T) {
			for _, selector := range []string{op.ID, op.Method + " " + op.Path} {
				resolved, _, err := r.Find(selector, op.Method)
				if err != nil || resolved.ID != op.ID {
					t.Fatal("operation cannot be resolved", selector, err)
				}
			}
			description, err := json.Marshal(r.Description(op))
			if err != nil || !strings.Contains(string(description), op.ID) {
				t.Fatal("operation cannot be described", err)
			}
			pairs := []Pair{}
			expectedPath := op.Path
			for _, p := range op.Parameters {
				if p.Name == "X-Compatibility-Date" {
					continue
				}
				value := schemaExample(t, r, p.Schema, 1, 0)
				values := []any{value}
				if array, ok := value.([]any); ok {
					values = array
				}
				for _, value := range values {
					text := fmt.Sprint(value)
					if p.Name == "X-Tenant" {
						text = "tranquility"
					}
					pairs = append(pairs, Pair{p.In + "." + p.Name, text})
					if p.In == "path" {
						expectedPath = strings.ReplaceAll(expectedPath, "{"+p.Name+"}", url.PathEscape(text))
					}
				}
			}
			var body []byte
			if op.Body != nil {
				schema, err := r.JSONBodySchema(op)
				if err != nil {
					t.Fatal("body schema unsupported", err)
				}
				body, err = json.Marshal(schemaExample(t, r, schema, 1, 0))
				if err != nil {
					t.Fatal(err)
				}
			}
			req, err := Build(r, op, nil, pairs, body, spec.CompatibilityDate)
			if err != nil {
				t.Fatal("valid representative request failed", err)
			}
			if op.RateLimit != nil && req.RateGroup != op.RateLimit.Group {
				t.Fatal("spec rate-limit group lost during dispatch")
			}
			u, err := url.Parse(req.URL)
			if err != nil || !Trusted(u) || req.Method != op.Method || u.EscapedPath() != expectedPath || strings.ContainsAny(req.URL, "{}") || req.Header.Get("X-Compatibility-Date") != spec.CompatibilityDate || req.Header.Get("Authorization") != "" {
				t.Fatal("incorrect request routing or managed headers", req, err)
			}
			if len(body) > 0 && (string(req.Body) != string(body) || req.Header.Get("Content-Type") != "application/json") {
				t.Fatal("request body lost or changed")
			}
			for _, p := range op.Parameters {
				if p.Name == "X-Compatibility-Date" {
					continue
				}
				values := []string{}
				for _, pair := range pairs {
					if pair.Key == p.In+"."+p.Name {
						values = append(values, pair.Value)
					}
				}
				schema, _ := r.Resolve(p.Schema)
				if p.In == "query" {
					expected := values
					if spec.String(schema, "type") == "array" && p.Explode != nil && !*p.Explode {
						expected = []string{strings.Join(values, ",")}
					}
					got := u.Query()[p.Name]
					if fmt.Sprint(got) != fmt.Sprint(expected) {
						t.Fatal("query serialization mismatch", p.Name, got, expected)
					}
				}
				if p.In == "header" && req.Header.Get(p.Name) != strings.Join(values, ",") {
					t.Fatal("header serialization mismatch", p.Name)
				}
				if p.Required {
					without := []Pair{}
					for _, pair := range pairs {
						if pair.Key != p.In+"."+p.Name {
							without = append(without, pair)
						}
					}
					_, err := Build(r, op, nil, without, body, spec.CompatibilityDate)
					if err == nil || !strings.Contains(err.Error(), "missing "+p.In+"."+p.Name) {
						t.Fatal("missing required parameter was not reported", p.Name, err)
					}
				}
			}
			if op.Body != nil && op.Body["required"] == true {
				_, err := Build(r, op, nil, pairs, nil, spec.CompatibilityDate)
				if err == nil || !strings.Contains(err.Error(), "request requires") {
					t.Fatal("missing required body was not reported", err)
				}
			}
		})
	}
	if len(r.Operations) == 0 {
		t.Fatal("no operations checked")
	}
	t.Logf("Built valid requests for all %d bundled operations", len(r.Operations))
}

// Examples are constructed from the pinned schemas, including every optional
// property/parameter. Unsupported shapes fail this test, never skip coverage.
func schemaExample(t *testing.T, r *spec.Registry, s spec.Object, seed, depth int) any {
	t.Helper()
	if depth > 32 {
		t.Fatal("recursive schema requires an explicit conformance fixture")
	}
	s, err := r.Resolve(s)
	if err != nil {
		t.Fatal(err)
	}
	if values, ok := s["enum"].([]any); ok && len(values) > 0 {
		return values[(seed-1)%len(values)]
	}
	if value, ok := s["default"]; ok {
		return value
	}
	switch spec.String(s, "type") {
	case "integer", "number":
		if minimum, ok := s["minimum"]; ok {
			return minimum
		}
		return json.Number(strconv.Itoa(seed))
	case "boolean":
		return true
	case "null":
		return nil
	case "string":
		switch spec.String(s, "format") {
		case "uuid":
			return fmt.Sprintf("00000000-0000-4000-8000-%012d", seed)
		case "date":
			return "2026-08-18"
		case "date-time":
			return "2026-08-18T12:00:00Z"
		}
		text := fmt.Sprintf("x%d", seed)
		if minimum, ok := s["minLength"]; ok {
			length, _ := strconv.Atoi(fmt.Sprint(minimum))
			if length > 4096 {
				t.Fatal("long string needs an explicit fixture")
			}
			if length > len(text) {
				text += strings.Repeat("x", length-len(text))
			}
		}
		if maximum, ok := s["maxLength"]; ok {
			length, _ := strconv.Atoi(fmt.Sprint(maximum))
			if len(text) > length {
				text = text[:length]
			}
		}
		return text
	case "array":
		count := 1
		if minimum, ok := s["minItems"]; ok {
			count, _ = strconv.Atoi(fmt.Sprint(minimum))
			count = max(1, count)
		}
		if count > 1000 {
			t.Fatal("large fixture requires explicit conformance review")
		}
		items, ok := s["items"].(map[string]any)
		if !ok {
			t.Fatal("array has no usable item schema")
		}
		result := []any{}
		for i := 0; i < count; i++ {
			result = append(result, schemaExample(t, r, items, seed+i, depth+1))
		}
		return result
	case "object":
		properties, _ := s["properties"].(map[string]any)
		keys := []string{}
		for key := range properties {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		result := map[string]any{}
		for _, key := range keys {
			property, ok := properties[key].(map[string]any)
			if !ok {
				t.Fatal("property requires explicit conformance fixture", key)
			}
			result[key] = schemaExample(t, r, property, seed, depth+1)
		}
		return result
	default:
		t.Fatal("schema shape needs an explicit conformance fixture", s)
		return nil
	}
}
