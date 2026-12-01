package spec

import "fmt"

// CursorPagination identifies an unambiguous cursor envelope and its record IDs.
// It deliberately excludes legacy ID-based pagination and unknown envelope shapes.
type CursorPagination struct {
	RecordsField string
	IDSchema     Object
}

// CursorPagination returns nil for other pagination styles and an error when a
// declared cursor operation cannot be aggregated without guessing its shape.
func (r *Registry) CursorPagination(op Operation) (*CursorPagination, error) {
	if op.Method != "GET" {
		return nil, nil
	}
	parameters := map[string]bool{}
	for _, p := range op.Parameters {
		if p.In == "query" && (p.Name == "before" || p.Name == "after") {
			s, err := r.Resolve(p.Schema)
			if err != nil || String(s, "type") != "string" {
				return nil, fmt.Errorf("cursor parameters must be strings")
			}
			parameters[p.Name] = true
		}
	}
	if !parameters["before"] || !parameters["after"] {
		return nil, nil
	}
	response, ok := op.Responses["200"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("cursor operation has no documented 200 response")
	}
	response, err := r.Resolve(response)
	if err != nil {
		return nil, err
	}
	content, _ := response["content"].(map[string]any)
	media, _ := content["application/json"].(map[string]any)
	schema, _ := media["schema"].(map[string]any)
	schema, err = r.Resolve(schema)
	if err != nil || String(schema, "type") != "object" {
		return nil, fmt.Errorf("cursor pagination requires a documented object envelope")
	}
	properties, _ := schema["properties"].(map[string]any)
	if len(properties) != 2 {
		return nil, fmt.Errorf("cursor envelope must contain cursor and exactly one record array")
	}
	cursor, _ := properties["cursor"].(map[string]any)
	cursor, err = r.Resolve(cursor)
	if err != nil || String(cursor, "type") != "object" {
		return nil, fmt.Errorf("cursor envelope has no documented cursor object")
	}
	positions, _ := cursor["properties"].(map[string]any)
	for _, name := range []string{"before", "after"} {
		position, _ := positions[name].(map[string]any)
		position, err = r.Resolve(position)
		if err != nil || String(position, "type") != "string" {
			return nil, fmt.Errorf("cursor object must document before and after strings")
		}
	}
	for name, raw := range properties {
		if name == "cursor" {
			continue
		}
		array, _ := raw.(map[string]any)
		array, err = r.Resolve(array)
		if err != nil || String(array, "type") != "array" {
			return nil, fmt.Errorf("cursor envelope record field is not an array")
		}
		items, _ := array["items"].(map[string]any)
		items, err = r.Resolve(items)
		if err != nil || String(items, "type") != "object" {
			return nil, fmt.Errorf("cursor records must be objects with a required id")
		}
		required, _ := items["required"].([]any)
		hasID := false
		for _, field := range required {
			if field == "id" {
				hasID = true
			}
		}
		fields, _ := items["properties"].(map[string]any)
		id, _ := fields["id"].(map[string]any)
		id, err = r.Resolve(id)
		if err != nil || !hasID || (String(id, "type") != "string" && String(id, "type") != "integer") {
			return nil, fmt.Errorf("cursor records must have a required string or integer id")
		}
		return &CursorPagination{RecordsField: name, IDSchema: id}, nil
	}
	return nil, fmt.Errorf("cursor envelope has no record array")
}
