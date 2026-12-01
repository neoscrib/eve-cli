package spec

import (
	"fmt"
	"sort"
	"strings"
)

// JSONBodySchema returns the resolved application/json request schema.
func (r *Registry) JSONBodySchema(op Operation) (Object, error) {
	if op.Body == nil {
		return nil, fmt.Errorf("operation does not accept a body")
	}
	body, err := r.Resolve(op.Body)
	if err != nil {
		return nil, err
	}
	content, _ := body["content"].(map[string]any)
	media, ok := content["application/json"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("operation does not document a JSON request body")
	}
	schema, ok := media["schema"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("operation has no object schema for JSON body assignments")
	}
	return r.Resolve(schema)
}

// BodyFieldSchema resolves only explicitly named object properties. Array
// indexes, dictionaries, and composed schemas require a complete JSON body.
func (r *Registry) BodyFieldSchema(op Operation, path string) (Object, error) {
	parts := strings.Split(path, ".")
	if len(parts) > 64 {
		return nil, fmt.Errorf("body field nesting exceeds limit")
	}
	schema, err := r.JSONBodySchema(op)
	if err != nil {
		return nil, err
	}
	for i, part := range parts {
		if part == "" || strings.ContainsAny(part, "[]") {
			return nil, fmt.Errorf("body field paths require named object properties")
		}
		if String(schema, "type") != "object" || composed(schema) {
			return nil, fmt.Errorf("body field path requires an unambiguous object schema")
		}
		props, _ := schema["properties"].(map[string]any)
		for end := i + 2; end <= len(parts); end++ {
			if _, exists := props[strings.Join(parts[i:end], ".")]; exists {
				return nil, fmt.Errorf("literal dotted property names require a complete JSON body")
			}
		}
		child, ok := props[part].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("unknown body field %s", strings.Join(parts[:i+1], "."))
		}
		schema, err = r.Resolve(child)
		if err != nil {
			return nil, err
		}
	}
	if composed(schema) || String(schema, "type") == "" {
		return nil, fmt.Errorf("body field requires an unambiguous type")
	}
	switch String(schema, "type") {
	case "string", "integer", "number", "boolean", "null", "object", "array":
	default:
		return nil, fmt.Errorf("unsupported body field type")
	}
	return schema, nil
}

func composed(schema Object) bool {
	for _, key := range []string{"allOf", "anyOf", "oneOf"} {
		if _, present := schema[key]; present {
			return true
		}
	}
	return false
}

type BodyField struct {
	Path   string
	Schema Object
}

// BodyFields supplies deterministic completion candidates, bounded even when
// schemas contain recursive references. The schema remains authoritative.
func (r *Registry) BodyFields(op Operation) []BodyField {
	schema, err := r.JSONBodySchema(op)
	if err != nil {
		return nil
	}
	var fields []BodyField
	var walk func(Object, string, int)
	walk = func(s Object, prefix string, depth int) {
		if depth >= 16 || len(fields) >= 256 || String(s, "type") != "object" || composed(s) {
			return
		}
		props, _ := s["properties"].(map[string]any)
		names := make([]string, 0, len(props))
		for name := range props {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			if len(fields) >= 256 {
				return
			}
			path := prefix + name
			child, err := r.BodyFieldSchema(op, path)
			if err != nil {
				continue
			}
			fields = append(fields, BodyField{Path: path, Schema: child})
			if String(child, "type") == "object" {
				walk(child, path+".", depth+1)
			}
		}
	}
	walk(schema, "", 0)
	return fields
}
