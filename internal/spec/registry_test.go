package spec

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBundledRateLimitMetadata(t *testing.T) {
	r, err := Bundled()
	if err != nil {
		t.Fatal(err)
	}
	op, _, err := r.Find("/status", "GET")
	if err != nil || op.RateLimit == nil || op.RateLimit.Group != "status" || op.RateLimit.Window != "15m" || op.RateLimit.MaxTokens != 600 {
		t.Fatal("bundled rate-limit metadata missing", op.RateLimit, err)
	}
	b, err := json.Marshal(r.Description(op))
	if err != nil || !strings.Contains(string(b), `"x-rate-limit":{"group":"status","window-size":"15m","max-tokens":600}`) {
		t.Fatal("api describe omits rate-limit metadata", string(b), err)
	}
}

func TestEveryBundledOperation(t *testing.T) {
	r, e := Bundled()
	if e != nil {
		t.Fatal(e)
	}
	if len(r.Operations) < 200 {
		t.Fatal("unexpectedly small registry")
	}
	seen := map[string]bool{}
	for _, op := range r.Operations {
		if seen[op.ID] {
			t.Fatalf("duplicate %s", op.ID)
		}
		seen[op.ID] = true
		resolved, _, e := r.Find(op.ID, "")
		if e != nil || resolved.Path != op.Path {
			t.Errorf("%s: %v", op.ID, e)
		}
		resolved, _, e = r.Find(op.Path, op.Method)
		if e != nil || resolved.ID != op.ID {
			t.Errorf("%s %s: %v", op.Method, op.Path, e)
		}
		for _, p := range op.Parameters {
			if _, e := r.Resolve(p.Schema); e != nil {
				t.Errorf("%s %s: %v", op.ID, p.Name, e)
			}
		}
		if strings.Contains(op.Path, "/latest/") {
			t.Fatal("moving alias")
		}
	}
}
func TestAmbiguousPath(t *testing.T) {
	r, _ := Bundled()
	if _, _, e := r.Find("/characters/{character_id}/contacts", ""); e == nil {
		t.Fatal("ambiguous method accepted")
	}
	if _, _, e := r.Find("NotAnOperation", ""); e == nil {
		t.Fatal("unknown accepted")
	}
}
func TestInvalidSpec(t *testing.T) {
	for _, s := range []string{`null`, `{"openapi":"3.1.0","paths":{"/x":null}}`, `{"openapi":"3.1.0","paths":{"/x":{"get":null}}}`, `{"openapi":"3.1.0","paths":{"/x":{"get":{"operationId":"x","parameters":[1]}}}}`, `{}`, `{"openapi":"2.0"}`, `{"openapi":"3.1.0","paths":{}}`} {
		if _, e := Load([]byte(s)); e == nil {
			t.Errorf("accepted %s", s)
		}
	}
}
