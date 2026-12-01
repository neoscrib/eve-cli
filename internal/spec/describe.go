package spec

import (
	"encoding/json"
	"strings"
)

// Description includes only components reachable from an operation, preserving
// local references and recursive schemas without expanding them indefinitely.
func (r *Registry) Description(op Operation) any {
	components := Object{}
	seen := map[string]bool{}
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			if ref, ok := x["$ref"].(string); ok && !seen[ref] {
				seen[ref] = true
				parts := strings.Split(ref, "/")
				if len(parts) == 4 && parts[0] == "#" && parts[1] == "components" {
					resolved, e := r.Resolve(Object{"$ref": ref})
					if e == nil {
						group, _ := components[parts[2]].(map[string]any)
						if group == nil {
							group = Object{}
							components[parts[2]] = group
						}
						group[parts[3]] = resolved
						walk(resolved)
					}
				}
			}
			for _, child := range x {
				walk(child)
			}
		case []any:
			for _, child := range x {
				walk(child)
			}
		}
	}
	b, _ := json.Marshal(op)
	var obj Object
	json.Unmarshal(b, &obj)
	walk(obj)
	return struct {
		Operation
		Components Object `json:"components,omitempty"`
	}{op, components}
}
