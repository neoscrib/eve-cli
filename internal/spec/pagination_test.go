package spec

import "testing"

func TestEveryModernCursorOperationHasAnUnambiguousRecordSchema(t *testing.T) {
	r, err := Bundled()
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, op := range r.Operations {
		positions := map[string]bool{}
		for _, p := range op.Parameters {
			if p.In == "query" {
				positions[p.Name] = true
			}
		}
		cursor, err := r.CursorPagination(op)
		if err != nil {
			t.Fatalf("%s: %v", op.ID, err)
		}
		if op.Method == "GET" && positions["before"] && positions["after"] {
			count++
			if cursor == nil || cursor.RecordsField == "" || cursor.IDSchema == nil {
				t.Fatalf("%s has no usable cursor metadata", op.ID)
			}
		} else if cursor != nil {
			t.Fatalf("%s was incorrectly classified as modern cursor pagination", op.ID)
		}
	}
	if count == 0 {
		t.Fatal("no cursor operations checked")
	}
}

func TestCursorPaginationRejectsAmbiguousSchemas(t *testing.T) {
	for _, tt := range []struct {
		name   string
		mutate func(Object, *Operation)
	}{
		{"extra metadata", func(s Object, _ *Operation) { s["properties"].(Object)["other"] = Object{"type": "string"} }},
		{"extra array", func(s Object, _ *Operation) { s["properties"].(Object)["other"] = Object{"type": "array"} }},
		{"scalar record field", func(s Object, _ *Operation) { s["properties"].(Object)["records"] = Object{"type": "integer"} }},
		{"missing required id", func(s Object, _ *Operation) {
			s["properties"].(Object)["records"].(Object)["items"].(Object)["required"] = []any{}
		}},
		{"boolean id", func(s Object, _ *Operation) {
			s["properties"].(Object)["records"].(Object)["items"].(Object)["properties"].(Object)["id"] = Object{"type": "boolean"}
		}},
		{"bad cursor object", func(s Object, _ *Operation) { s["properties"].(Object)["cursor"] = Object{"type": "array"} }},
		{"bad position type", func(s Object, _ *Operation) {
			s["properties"].(Object)["cursor"].(Object)["properties"].(Object)["before"] = Object{"type": "integer"}
		}},
		{"bad parameter type", func(_ Object, op *Operation) { op.Parameters[0].Schema = Object{"type": "integer"} }},
		{"missing response", func(_ Object, op *Operation) { op.Responses = Object{} }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			schema := Object{"type": "object", "properties": Object{
				"cursor":  Object{"type": "object", "properties": Object{"before": Object{"type": "string"}, "after": Object{"type": "string"}}},
				"records": Object{"type": "array", "items": Object{"type": "object", "required": []any{"id"}, "properties": Object{"id": Object{"type": "integer"}}}},
			}}
			op := Operation{Method: "GET", Parameters: []Parameter{{In: "query", Name: "before", Schema: Object{"type": "string"}}, {In: "query", Name: "after", Schema: Object{"type": "string"}}}, Responses: Object{"200": Object{"content": Object{"application/json": Object{"schema": schema}}}}}
			r := &Registry{}
			if cursor, err := r.CursorPagination(op); err != nil || cursor == nil || cursor.RecordsField != "records" {
				t.Fatal("invalid baseline fixture", cursor, err)
			}
			tt.mutate(schema, &op)
			if cursor, err := r.CursorPagination(op); err == nil || cursor != nil {
				t.Fatal("ambiguous cursor schema accepted", cursor, err)
			}
		})
	}
}
