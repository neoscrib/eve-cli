package spec

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func exactJSON(t *testing.T, text string) any {
	t.Helper()
	var result any
	if err := decodeJSON([]byte(text), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestSchemaValidationContracts(t *testing.T) {
	for _, tt := range []struct{ name, schema, valid, invalid string }{
		{"exact bound", `{"type":"integer","maximum":9007199254740992}`, `9007199254740992`, `9007199254740993`},
		{"exclusive bound", `{"type":"number","exclusiveMinimum":0,"exclusiveMaximum":1}`, `0.5`, `1`},
		{"decimal multiples", `{"type":"number","multipleOf":0.1}`, `0.3`, `0.31`},
		{"numeric enum equality", `{"enum":[1]}`, `1.0`, `2`},
		{"exact enum", `{"enum":[9223372036854775807]}`, `9223372036854775807`, `9223372036854775806`},
		{"unique numeric items", `{"type":"array","uniqueItems":true}`, `[1,2]`, `[1,1.0]`},
		{"exact unique items", `{"type":"array","uniqueItems":true}`, `[9223372036854775807,9223372036854775806]`, `[9223372036854775807,9223372036854775807]`},
		{"object uniqueness", `{"type":"array","uniqueItems":true}`, `[{"a":1},{"a":2}]`, `[{"a":1,"b":2},{"b":2,"a":1.0}]`},
		{"unicode length", `{"type":"string","minLength":1,"maxLength":1}`, `"😀"`, `"😀x"`},
		{"uuid", `{"type":"string","format":"uuid"}`, `"00000000-0000-4000-8000-000000000001"`, `"not-a-uuid"`},
		{"unknown format remains annotation", `{"type":"string","format":"custom-unknown","minLength":1}`, `"x"`, `""`},
		{"date", `{"type":"string","format":"date"}`, `"2024-02-29"`, `"2025-02-29"`},
		{"date-time", `{"type":"string","format":"date-time"}`, `"2026-08-18T12:00:00Z"`, `"2026-08-18T12:00:00"`},
		{"int32", `{"type":"integer","format":"int32"}`, `2147483647`, `2147483648`},
		{"int64", `{"type":"integer","format":"int64"}`, `9223372036854775807`, `9223372036854775808`},
		{"double", `{"type":"number","format":"double"}`, `1e20`, `1e400`},
		{"nullable", `{"type":["integer","null"],"format":"int64"}`, `null`, `"1"`},
		{"typed additional properties", `{"type":"object","additionalProperties":{"type":"integer"}}`, `{"key":1}`, `{"key":"1"}`},
		{"closed object", `{"type":"object","properties":{"a":{"type":"integer"}},"additionalProperties":false}`, `{"a":1}`, `{"b":1}`},
		{"property bounds", `{"type":"object","minProperties":1,"maxProperties":1}`, `{"a":1}`, `{"a":1,"b":2}`},
		{"conditional", `{"if":{"properties":{"mode":{"const":"on"}},"required":["mode"]},"then":{"required":["id"]}}`, `{"mode":"on","id":1}`, `{"mode":"on"}`},
		{"dependencies", `{"dependentRequired":{"a":["b"]}}`, `{"a":1,"b":2}`, `{"a":1}`},
		{"unevaluated properties", `{"allOf":[{"properties":{"a":{"type":"integer"}}}],"unevaluatedProperties":false}`, `{"a":1}`, `{"a":1,"b":2}`},
		{"oneOf", `{"oneOf":[{"type":"integer"},{"type":"string"}]}`, `1`, `true`},
		{"anyOf", `{"anyOf":[{"minimum":10},{"maximum":0}]}`, `12`, `5`},
		{"not", `{"not":{"const":1}}`, `2`, `1`},
		{"tuple", `{"type":"array","prefixItems":[{"type":"integer"}],"items":false}`, `[1]`, `[1,2]`},
		{"contains", `{"type":"array","contains":{"const":1},"minContains":1}`, `[2,1]`, `[2,3]`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := &Registry{}
			schema := exactJSON(t, tt.schema)
			if err := r.Validate(schema, exactJSON(t, tt.valid)); err != nil {
				t.Fatal("valid value rejected", err)
			}
			if err := r.Validate(schema, exactJSON(t, tt.invalid)); err == nil {
				t.Fatal("invalid value accepted")
			}
		})
	}
}

func TestValidationIsOfflineAndDoesNotDiscloseRejectedValues(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	defer server.Close()
	r := &Registry{Document: Object{"components": Object{"schemas": Object{"ID": Object{"type": "integer", "maximum": json.Number("9007199254740992")}}}}}
	if err := r.Validate(Object{"$ref": "#/components/schemas/ID"}, json.Number("9007199254740993")); err == nil {
		t.Fatal("local reference bound ignored")
	}
	for _, ref := range []string{server.URL + "/schema.json", "file:///tmp/schema.json", "#/missing"} {
		if err := r.Validate(Object{"$ref": ref}, json.Number("1")); err == nil {
			t.Fatal("unsupported reference accepted", ref)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("validator made a network request")
	}
	schema := exactJSON(t, `{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"id":{"type":"integer"}}}}}}`)
	err := r.Validate(schema, exactJSON(t, `{"items":[{"id":"sensitive-rejected-value"}]}`))
	if err == nil || strings.Contains(err.Error(), "sensitive-rejected-value") || !strings.Contains(err.Error(), "/items/0/id") || !strings.Contains(err.Error(), "integer") {
		t.Fatal("unsafe or unhelpful diagnostic", err)
	}
	err = r.Validate(Object{"type": "string", "format": "uuid"}, "sensitive-rejected-value")
	if err == nil || strings.Contains(err.Error(), "sensitive-rejected-value") || !strings.Contains(err.Error(), "uuid") {
		t.Fatal("format diagnostic disclosed rejected value", err)
	}
}

func TestValidationRejectsMalformedSchemasAndBoundedInputs(t *testing.T) {
	r := &Registry{}
	for _, schema := range []string{`{"type":"unknown"}`, `{"oneOf":[1]}`, `{"required":[1]}`, `{"minimum":"0"}`, `{"multipleOf":0}`, `{"pattern":"["}`} {
		if err := r.Validate(exactJSON(t, schema), json.Number("1")); err == nil {
			t.Fatal("invalid schema accepted", schema)
		}
	}
	for _, value := range []any{json.Number("NaN"), json.Number("true"), json.Number("+1"), json.Number("01"), json.Number("1e-1000000000"), json.Number(strings.Repeat("1", 1025))} {
		if err := r.Validate(Object{"type": "number"}, value); err == nil {
			t.Fatal("unbounded or invalid input accepted")
		}
	}
	value := any(nil)
	for range 66 {
		value = []any{value}
	}
	if err := r.Validate(Object{}, value); err == nil {
		t.Fatal("unbounded nesting accepted")
	}
	if err := r.Validate(true, json.Number("1")); err != nil {
		t.Fatal("true schema rejected", err)
	}
	if err := r.Validate(false, json.Number("1")); err == nil {
		t.Fatal("false schema accepted")
	}
}

func FuzzValidationNumbers(f *testing.F) {
	for _, seed := range []string{"1", "9223372036854775807", "0.3", "NaN", "true", "1e-4096", "1e-1000000000", "+1", "01"} {
		f.Add(seed)
	}
	r := &Registry{}
	schema := Object{"type": "number", "minimum": json.Number("-1e20"), "maximum": json.Number("1e20"), "multipleOf": json.Number("0.1")}
	f.Fuzz(func(t *testing.T, text string) {
		if len(text) > 2048 {
			return
		}
		if err := r.Validate(schema, json.Number(text)); err == nil && !json.Valid([]byte(text)) {
			t.Fatal("non-JSON numeric literal passed validation")
		}
	})
}

func TestSchemaCompilationAndValidationAreConcurrent(t *testing.T) {
	r := &Registry{}
	s := Object{"type": "integer", "format": "int64", "minimum": json.Number("9007199254740992")}
	var wg sync.WaitGroup
	for range 24 {
		wg.Go(func() {
			if err := r.Validate(s, json.Number("9007199254740993")); err != nil {
				t.Error(err)
			}
			if err := r.Validate(s, json.Number("9007199254740991")); err == nil {
				t.Error("exact bound ignored")
			}
		})
	}
	wg.Wait()
}

func TestRegistryPreservesSchemaNumbersAcrossLoading(t *testing.T) {
	r, err := Load([]byte(`{"openapi":"3.1.0","paths":{"/test":{"post":{"operationId":"Test","parameters":[{"name":"id","in":"query","schema":{"type":"integer","minimum":9007199254740993}}],"requestBody":{"content":{"application/json":{"schema":{"type":"integer","maximum":9223372036854775807}}}},"responses":{}}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	op := r.Operations[0]
	if op.Parameters[0].Schema["minimum"] != json.Number("9007199254740993") {
		t.Fatal("parameter bound lost precision")
	}
	body, err := r.JSONBodySchema(op)
	if err != nil || body["maximum"] != json.Number("9223372036854775807") {
		t.Fatal("body bound lost precision", err)
	}
	if err := r.Validate(op.Parameters[0].Schema, json.Number("9007199254740992")); err == nil {
		t.Fatal("rounded bound accepted invalid value")
	}
	if err := r.Validate(body, json.Number("9223372036854775808")); err == nil {
		t.Fatal("rounded maximum accepted invalid value")
	}
}
