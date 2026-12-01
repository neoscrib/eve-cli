package esi

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/neoscrib/eve-cli/internal/spec"
)

func objectBodyOperation(schema spec.Object) spec.Operation {
	return spec.Operation{ID: "synthetic", Method: "PUT", Path: "/test", Body: spec.Object{"required": true, "content": spec.Object{"application/json": spec.Object{"schema": schema}}}}
}

func TestBodyFieldsPreserveTypesAndRepeatedOrder(t *testing.T) {
	r := registry(t)
	schema := spec.Object{"type": "object", "required": []any{"name", "nested", "ids", "enabled"}, "properties": spec.Object{
		"name":    spec.Object{"type": "string"},
		"enabled": spec.Object{"type": "boolean"},
		"nested":  spec.Object{"type": "object", "required": []any{"id"}, "properties": spec.Object{"id": spec.Object{"type": "integer"}, "price": spec.Object{"type": "number"}}},
		"ids":     spec.Object{"type": "array", "items": spec.Object{"type": "integer"}},
		"tags":    spec.Object{"type": "array", "items": spec.Object{"type": "string"}},
	}}
	op := objectBodyOperation(schema)
	pairs, err := Parse([]string{"body.name=true=null=[1]=a=b", "body.nested.id=9223372036854775807", "body.ids=3", "body.nested.price=1.25", "body.ids=2", "body.enabled=false", "body.tags=a,b", "body.tags=[34]"})
	if err != nil {
		t.Fatal(err)
	}
	req, err := Build(r, op, nil, pairs, nil, spec.CompatibilityDate)
	if err != nil {
		t.Fatal(err)
	}
	value, err := Decode(req.Body)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := Decode([]byte(`{"name":"true=null=[1]=a=b","nested":{"id":9223372036854775807,"price":1.25},"ids":[3,2],"enabled":false,"tags":["a,b","[34]"]}`))
	if !reflect.DeepEqual(value, want) || req.Header.Get("Content-Type") != "application/json" {
		t.Fatal(string(req.Body), value)
	}
}

func TestBodyFieldsRealOperations(t *testing.T) {
	r := registry(t)
	for _, tt := range []struct {
		id   string
		args []string
		want string
	}{
		{"PostCharactersCharacterIdMailLabels", []string{"character_id=12345678", "body.name=CLI label", "body.color=#ffffff"}, `{"name":"CLI label","color":"#ffffff"}`},
		{"PutCharactersCharacterIdMailMailId", []string{"character_id=12345678", "mail_id=42", "body.read=true", "body.labels=3", "body.labels=1"}, `{"read":true,"labels":[3,1]}`},
		{"PostCharactersCharacterIdMail", []string{"character_id=12345678", "body.subject=Synthetic subject", "body.body=literal=true", "body.recipients=[{\"recipient_id\":9223372036854775807,\"recipient_type\":\"character\"}]"}, `{"subject":"Synthetic subject","body":"literal=true","recipients":[{"recipient_id":9223372036854775807,"recipient_type":"character"}]}`},
	} {
		t.Run(tt.id, func(t *testing.T) {
			op, _, err := r.Find(tt.id, "")
			if err != nil {
				t.Fatal(err)
			}
			pairs, _ := Parse(tt.args)
			req, err := Build(r, op, nil, pairs, nil, spec.CompatibilityDate)
			if err != nil {
				t.Fatal(err)
			}
			got, _ := Decode(req.Body)
			want, _ := Decode([]byte(tt.want))
			if !reflect.DeepEqual(got, want) {
				t.Fatal(string(req.Body))
			}
		})
	}
}

func TestBodyFieldsFailWithoutGuessing(t *testing.T) {
	r := registry(t)
	schema := spec.Object{"type": "object", "required": []any{"name"}, "properties": spec.Object{
		"name":    spec.Object{"type": "string", "minLength": float64(1)},
		"id":      spec.Object{"type": "integer"},
		"enabled": spec.Object{"type": "boolean"},
		"role":    spec.Object{"type": "string", "enum": []any{"allowed"}},
		"ids":     spec.Object{"type": "array", "maxItems": float64(2), "items": spec.Object{"type": "integer"}},
		"nested":  spec.Object{"type": "object", "required": []any{"id"}, "properties": spec.Object{"id": spec.Object{"type": "integer"}}},
		"rows":    spec.Object{"type": "array", "items": spec.Object{"type": "object", "required": []any{"id"}, "properties": spec.Object{"id": spec.Object{"type": "integer"}}}},
	}}
	op := objectBodyOperation(schema)
	for _, args := range [][]string{
		{"body.unknown=value"}, {"body.name="}, {"body.id=1"}, {"body.name=a", "body.name=b"},
		{"body.name=a", "body.id=01"}, {"body.name=a", "body.id=+1"}, {"body.name=a", "body.id=1.5"}, {"body.name=a", "body.id=9223372036854775808"},
		{"body.name=a", "body.enabled=yes"}, {"body.name=a", "body.role=invalid"},
		{"body.name=a", "body.ids=1,2"}, {"body.name=a", "body.ids=[1,2]"}, {"body.name=a", "body.ids=1", "body.ids=2", "body.ids=3"},
		{"body.name=a", "body.nested.id=1", "body.nested={\"id\":2}"}, {"body.name=a", "body.nested={\"id\":2}", "body.nested.id=1"},
		{"body.name=a", "body.nested={}"}, {"body.name=a", "body.nested={\"id\":1} junk"},
		{"body.name=a", "body.rows=[{}]"}, {"body.name=a", "body.rows=[]", "body.rows=[]"},
		{"body.name=a", "body.rows.0.id=1"}, {"body.name=a", "body.nested..id=1"}, {"body.name=a", "body.=1"},
	} {
		pairs, _ := Parse(args)
		if _, err := Build(r, op, nil, pairs, nil, spec.CompatibilityDate); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
	pairs, _ := Parse([]string{"body.name=value"})
	if _, err := Build(r, op, nil, pairs, []byte(`{"name":"raw"}`), spec.CompatibilityDate); err == nil || !strings.Contains(err.Error(), "cannot be combined") {
		t.Fatal("mixed body sources accepted", err)
	}
	noBody := spec.Operation{ID: "public", Method: "GET", Path: "/test"}
	if _, err := Build(r, noBody, nil, pairs, nil, spec.CompatibilityDate); err == nil {
		t.Fatal("body accepted by a bodyless operation")
	}
	arrayBody := objectBodyOperation(spec.Object{"type": "array", "items": spec.Object{"type": "integer"}})
	if _, err := Build(r, arrayBody, nil, pairs, nil, spec.CompatibilityDate); err == nil {
		t.Fatal("object assignments accepted for a root array")
	}
}

func TestBodyFieldsExplicitNamespaceAndCompleteObject(t *testing.T) {
	r := registry(t)
	op := objectBodyOperation(spec.Object{"type": "object", "properties": spec.Object{"name": spec.Object{"type": "string"}, "nested": spec.Object{"type": "object", "properties": spec.Object{"id": spec.Object{"type": "integer"}}}}})
	op.Parameters = []spec.Parameter{{In: "query", Name: "name", Schema: spec.Object{"type": "string"}}}
	pairs, _ := Parse([]string{"query.name=filter", "body.name=payload", "body.nested={\"id\":9223372036854775807}"})
	req, err := Build(r, op, nil, pairs, nil, spec.CompatibilityDate)
	if err != nil || !strings.Contains(req.URL, "name=filter") || !json.Valid(req.Body) || !strings.Contains(string(req.Body), `"id":9223372036854775807`) {
		t.Fatal(req, err)
	}
}
