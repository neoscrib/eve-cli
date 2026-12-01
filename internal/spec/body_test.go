package spec

import (
	"reflect"
	"strings"
	"testing"
)

func TestBodyFieldDiscoveryFromBundledSchemas(t *testing.T) {
	r, err := Bundled()
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, op := range r.Operations {
		fields := r.BodyFields(op)
		if op.Body == nil && len(fields) != 0 {
			t.Fatalf("unexpected fields on %s", op.ID)
		}
		if len(fields) > 0 {
			count++
		}
		previous := ""
		for _, field := range fields {
			schema, err := r.BodyFieldSchema(op, field.Path)
			if err != nil || !reflect.DeepEqual(schema, field.Schema) || field.Path <= previous {
				t.Fatalf("invalid discovery for %s: %s %v", op.ID, field.Path, err)
			}
			previous = field.Path
		}
	}
	if count == 0 {
		t.Fatal("no object bodies discovered")
	}
	mail, _, err := r.Find("PutCharactersCharacterIdMailMailId", "PUT")
	if err != nil {
		t.Fatal(err)
	}
	fields := r.BodyFields(mail)
	if len(fields) != 2 || fields[0].Path != "labels" || fields[1].Path != "read" {
		t.Fatal(fields)
	}
}

func TestBodyFieldPathsRejectAmbiguousShapes(t *testing.T) {
	for _, tt := range []struct {
		name, path string
		mutate     func(Object)
	}{
		{"unknown field", "unknown", func(Object) {}},
		{"empty segment", "nested..name", func(Object) {}},
		{"array indexes", "ids.0", func(Object) {}},
		{"bracket indexes", "ids[0]", func(Object) {}},
		{"dictionary", "other.name", func(Object) {}},
		{"literal dot", "nested.name", func(s Object) { s["properties"].(Object)["nested.name"] = Object{"type": "string"} }},
		{"composed parent", "nested.name", func(s Object) { s["allOf"] = []any{Object{"type": "object"}} }},
		{"composed leaf", "nested.name", func(s Object) {
			s["properties"].(Object)["nested"].(Object)["properties"].(Object)["name"].(Object)["oneOf"] = []any{Object{"type": "string"}}
		}},
		{"union type", "nested.name", func(s Object) {
			s["properties"].(Object)["nested"].(Object)["properties"].(Object)["name"].(Object)["type"] = []any{"string", "null"}
		}},
		{"unknown type", "nested.name", func(s Object) {
			s["properties"].(Object)["nested"].(Object)["properties"].(Object)["name"].(Object)["type"] = "custom"
		}},
		{"depth cap", strings.Repeat("nested.", 65) + "name", func(Object) {}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := Object{"type": "object", "properties": Object{"nested": Object{"type": "object", "properties": Object{"name": Object{"type": "string"}}}, "ids": Object{"type": "array", "items": Object{"type": "integer"}}}, "additionalProperties": true}
			op := Operation{Body: Object{"content": Object{"application/json": Object{"schema": s}}}}
			r := &Registry{}
			if _, err := r.BodyFieldSchema(op, "nested.name"); err != nil {
				t.Fatal("invalid baseline", err)
			}
			tt.mutate(s)
			if _, err := r.BodyFieldSchema(op, tt.path); err == nil {
				t.Fatal("ambiguous path accepted")
			}
		})
	}
}

func TestBodyFieldLocalReferencesAndBoundedRecursion(t *testing.T) {
	r := &Registry{Document: Object{"components": Object{"schemas": Object{
		"Node": Object{"type": "object", "properties": Object{"name": Object{"type": "string"}, "next": Object{"$ref": "#/components/schemas/Node"}}},
	}}}}
	op := Operation{Body: Object{"content": Object{"application/json": Object{"schema": Object{"$ref": "#/components/schemas/Node"}}}}}
	if schema, err := r.BodyFieldSchema(op, "next.name"); err != nil || String(schema, "type") != "string" {
		t.Fatal(schema, err)
	}
	fields := r.BodyFields(op)
	if len(fields) == 0 || len(fields) > 256 {
		t.Fatal("recursive discovery was not bounded", len(fields))
	}
}
