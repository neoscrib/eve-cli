package esi

import (
	"encoding/json"
	"github.com/neoscrib/eve-cli/internal/spec"
	"net/url"
	"strings"
	"testing"
)

func registry(t *testing.T) *spec.Registry {
	t.Helper()
	r, e := spec.Bundled()
	if e != nil {
		t.Fatal(e)
	}
	return r
}
func TestParse(t *testing.T) {
	p, e := Parse([]string{"name=a=b", "name=c", "empty="})
	if e != nil || len(p) != 3 || p[0].Value != "a=b" || p[1].Value != "c" || p[2].Value != "" {
		t.Fatalf("%v %v", p, e)
	}
	for _, s := range []string{"noequal", "=bad"} {
		if _, e := Parse([]string{s}); e == nil {
			t.Fatalf("accepted %q", s)
		}
	}
}
func TestBuildRealMarketOperation(t *testing.T) {
	r := registry(t)
	op, paths, e := r.Find("/markets/10000002/orders/", "GET")
	if e != nil {
		t.Fatal(e)
	}
	pairs, _ := Parse([]string{"order_type=sell", "type_id=34", "page=2"})
	req, e := Build(r, op, paths, pairs, nil, spec.CompatibilityDate)
	if e != nil {
		t.Fatal(e)
	}
	u, _ := url.Parse(req.URL)
	if u.Path != "/markets/10000002/orders" || u.Query().Get("type_id") != "34" || u.Query().Get("page") != "2" {
		t.Fatal(req)
	}
	if req.Header.Get("X-Compatibility-Date") != spec.CompatibilityDate {
		t.Fatal(req.Header)
	}
	for _, args := range [][]string{{"order_type=invalid"}, {"order_type=sell", "page=0"}, {"order_type=sell", "page=abc"}, {"order_type=sell", "unknown=4"}, {"order_type=sell", "page=1", "page=2"}, {}} {
		p, _ := Parse(args)
		if _, e := Build(r, op, paths, p, nil, spec.CompatibilityDate); e == nil {
			t.Errorf("accepted %v", args)
		}
	}
}
func TestArraysAndEncoding(t *testing.T) {
	r := registry(t)
	op := spec.Operation{ID: "test", Method: "GET", Path: "/test/{id}", Parameters: []spec.Parameter{{Name: "id", In: "path", Required: true, Schema: spec.Object{"type": "string"}}, {Name: "value", In: "query", Schema: spec.Object{"type": "array", "items": spec.Object{"type": "string"}}}}}
	p, _ := Parse([]string{"id=a b?c", "value=a=b&c", "value=two words"})
	req, e := Build(r, op, nil, p, nil, spec.CompatibilityDate)
	if e != nil {
		t.Fatal(e)
	}
	u, _ := url.Parse(req.URL)
	values := u.Query()["value"]
	if len(values) != 2 || values[0] != "a=b&c" || values[1] != "two words" || !strings.Contains(u.EscapedPath(), "%3F") {
		t.Fatal(req.URL)
	}
	for _, s := range []string{".", "..", "a/b", "a\\b"} {
		if _, e := Build(r, op, nil, []Pair{{"id", s}}, nil, spec.CompatibilityDate); e == nil {
			t.Errorf("accepted path %q", s)
		}
	}
}
func TestJSONBodies(t *testing.T) {
	r := registry(t)
	op, paths, e := r.Find("/universe/names", "POST")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = Build(r, op, paths, nil, []byte(`[34,35,36]`), spec.CompatibilityDate); e != nil {
		t.Fatal(e)
	}
	for _, body := range []string{`["34"]`, `{"id":34}`, `[34] true`, `[34] junk`} {
		if _, e := Build(r, op, paths, nil, []byte(body), spec.CompatibilityDate); e == nil {
			t.Errorf("accepted %s", body)
		}
	}
}

func TestBooleanBodySchemasAreNotIgnored(t *testing.T) {
	r := registry(t)
	for _, allowed := range []bool{false, true} {
		op := spec.Operation{ID: "synthetic", Method: "POST", Path: "/test", Body: spec.Object{"required": true, "content": spec.Object{"application/json": spec.Object{"schema": allowed}}}}
		_, err := Build(r, op, nil, nil, []byte(`{"id":1}`), spec.CompatibilityDate)
		if (err == nil) != allowed {
			t.Fatal("boolean body schema ignored", allowed, err)
		}
	}
}
func TestValidation(t *testing.T) {
	r := registry(t)
	s := spec.Object{"type": "object", "required": []any{"id"}, "additionalProperties": false, "properties": spec.Object{"id": spec.Object{"type": "integer"}, "name": spec.Object{"type": "string", "pattern": "^[a-z]+$"}}}
	for _, input := range []string{`{}`, `{"id":1,"extra":2}`, `{"id":1.1}`, `{"id":1,"name":"12"}`} {
		v, e := Decode([]byte(input))
		if e != nil {
			t.Fatal(e)
		}
		if e := Validate(r, s, v); e == nil {
			t.Errorf("accepted %s", input)
		}
	}
	v, _ := Decode([]byte(`{"id":9223372036854775807}`))
	if e := Validate(r, s, v); e != nil {
		t.Fatal(e)
	}
	if v.(map[string]any)["id"] != json.Number("9223372036854775807") {
		t.Fatal(v)
	}
}
func FuzzParse(f *testing.F) {
	f.Add("x=a=b")
	f.Add("key=")
	f.Fuzz(func(t *testing.T, s string) {
		pairs, e := Parse([]string{s})
		if e == nil {
			if len(pairs) != 1 || pairs[0].Key+"="+pairs[0].Value != s {
				t.Fatalf("invalid round trip")
			}
		}
	})
}
