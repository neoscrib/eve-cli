package spec

import "testing"

func TestEveryLegacyIDOperationHasUsableMetadata(t *testing.T) {
	r, err := Bundled()
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, op := range r.Operations {
		paging, err := r.IDPagination(op)
		if err != nil {
			t.Fatalf("%s: %v", op.ID, err)
		}
		declared := false
		for _, p := range op.Parameters {
			if p.In == "query" && (p.Name == "from_id" || p.Name == "last_mail_id") {
				declared = true
			}
		}
		if op.Method == "GET" && declared {
			count++
			if paging == nil || paging.IDSchema == nil {
				t.Fatalf("%s has no usable ID metadata", op.ID)
			}
			if paging.Parameter == "from_id" && (!paging.Inclusive || paging.IDField != "transaction_id") || paging.Parameter == "last_mail_id" && (paging.Inclusive || paging.IDField != "mail_id") {
				t.Fatalf("incorrect ID semantics: %+v", paging)
			}
		} else if paging != nil {
			t.Fatalf("incorrectly classified %s", op.ID)
		}
	}
	if count != 3 {
		t.Fatalf("review legacy pagination contracts for %d operations (expected 3)", count)
	}
}

func TestIDPaginationRequiresDocumentedParameterAndRecordTypes(t *testing.T) {
	for _, tt := range []struct {
		name   string
		mutate func(*Operation, Object)
	}{
		{"noninteger parameter", func(op *Operation, _ Object) { op.Parameters[0].Schema = Object{"type": "string"} }},
		{"ambiguous cursors", func(op *Operation, _ Object) {
			op.Parameters = append(op.Parameters, Parameter{In: "query", Name: "last_mail_id", Schema: Object{"type": "integer"}})
		}},
		{"no response", func(op *Operation, _ Object) { op.Responses = Object{} }},
		{"nonarray response", func(_ *Operation, schema Object) { schema["type"] = "object" }},
		{"nonobject records", func(_ *Operation, schema Object) { schema["items"].(Object)["type"] = "string" }},
		{"unknown ID field", func(_ *Operation, schema Object) {
			schema["items"].(Object)["properties"] = Object{"other_id": Object{"type": "integer"}}
		}},
		{"noninteger record ID", func(_ *Operation, schema Object) {
			schema["items"].(Object)["properties"].(Object)["transaction_id"] = Object{"type": "string"}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			schema := Object{"type": "array", "items": Object{"type": "object", "properties": Object{"transaction_id": Object{"type": "integer"}}}}
			op := Operation{Method: "GET", Parameters: []Parameter{{In: "query", Name: "from_id", Schema: Object{"type": "integer"}}}, Responses: Object{"200": Object{"content": Object{"application/json": Object{"schema": schema}}}}}
			r := &Registry{}
			if paging, err := r.IDPagination(op); err != nil || paging == nil {
				t.Fatal("invalid baseline", err)
			}
			tt.mutate(&op, schema)
			if paging, err := r.IDPagination(op); err == nil || paging != nil {
				t.Fatal("unsupported schema accepted", paging, err)
			}
		})
	}
}
