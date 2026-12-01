package esi

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/neoscrib/eve-cli/internal/spec"
)

func bodyFields(r *spec.Registry, op spec.Operation, fields []Pair) ([]byte, error) {
	result := map[string]any{}
	values := map[string][]string{}
	order := []string{}
	for _, field := range fields {
		path := strings.TrimPrefix(field.Key, "body.")
		if _, exists := values[path]; !exists {
			for existing := range values {
				if strings.HasPrefix(path, existing+".") || strings.HasPrefix(existing, path+".") {
					return nil, fmt.Errorf("conflicting body field paths; assign a parent or its children, not both")
				}
			}
			order = append(order, path)
		}
		values[path] = append(values[path], field.Value)
	}
	for _, path := range order {
		schema, err := r.BodyFieldSchema(op, path)
		if err != nil {
			return nil, fmt.Errorf("body.%s: %w; use eve api describe %s or a complete --body/--body-file", path, err, op.ID)
		}
		value, err := bodyFieldValue(r, schema, values[path])
		if err != nil {
			return nil, fmt.Errorf("body.%s: %w; use eve api describe %s", path, err, op.ID)
		}
		obj := result
		parts := strings.Split(path, ".")
		for _, part := range parts[:len(parts)-1] {
			if obj[part] == nil {
				obj[part] = map[string]any{}
			}
			obj = obj[part].(map[string]any) // Prefix collisions were rejected above.
		}
		obj[parts[len(parts)-1]] = value
	}
	b, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	if len(b) > MaxResponseBytes {
		return nil, fmt.Errorf("request body too large")
	}
	return b, nil
}

func bodyFieldValue(r *spec.Registry, schema spec.Object, values []string) (any, error) {
	kind := spec.String(schema, "type")
	if kind == "array" {
		items, _ := schema["items"].(map[string]any)
		items, err := r.Resolve(items)
		if err != nil {
			return nil, err
		}
		itemKind := spec.String(items, "type")
		if itemKind == "string" || itemKind == "integer" || itemKind == "number" || itemKind == "boolean" {
			array := []any{}
			for _, text := range values {
				value, err := bodyScalar(r, items, text)
				if err != nil {
					return nil, fmt.Errorf("array items: %w; repeat the field for each item or use a complete JSON body", err)
				}
				array = append(array, value)
			}
			return array, Validate(r, schema, array)
		}
	}
	if len(values) != 1 {
		return nil, fmt.Errorf("only arrays of scalars support repeated body fields")
	}
	if kind == "object" || kind == "array" {
		value, err := Decode([]byte(values[0]))
		if err != nil {
			return nil, fmt.Errorf("object and structured-array fields require valid JSON")
		}
		return value, Validate(r, schema, value)
	}
	return bodyScalar(r, schema, values[0])
}

func bodyScalar(r *spec.Registry, schema spec.Object, text string) (any, error) {
	// Strings are always literal, including JSON-looking strings. Other scalar
	// types require JSON syntax so that invalid numbers never reach the wire.
	if spec.String(schema, "type") == "string" {
		return text, Validate(r, schema, text)
	}
	value, err := Decode([]byte(text))
	if err != nil {
		return nil, fmt.Errorf("expected a JSON %s", spec.String(schema, "type"))
	}
	if spec.String(schema, "type") == "integer" {
		number, ok := value.(json.Number)
		if !ok {
			return nil, fmt.Errorf("expected signed 64-bit integer")
		}
		if _, err := number.Int64(); err != nil {
			return nil, fmt.Errorf("expected signed 64-bit integer")
		}
	}
	return value, Validate(r, schema, value)
}
