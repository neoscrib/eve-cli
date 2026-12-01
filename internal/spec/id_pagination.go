package spec

import "fmt"

// IDPagination describes the two documented legacy ID cursor contracts. The
// parameter and record field must both exist in the operation's schema; a new
// from_id parameter alone is not enough to guess its record identity.
type IDPagination struct {
	Parameter string
	IDField   string
	IDSchema  Object
	Inclusive bool
}

func (r *Registry) IDPagination(op Operation) (*IDPagination, error) {
	if op.Method != "GET" {
		return nil, nil
	}
	var paging *IDPagination
	for _, p := range op.Parameters {
		if p.In != "query" || (p.Name != "from_id" && p.Name != "last_mail_id") {
			continue
		}
		if paging != nil {
			return nil, fmt.Errorf("ambiguous ID cursor parameters")
		}
		s, err := r.Resolve(p.Schema)
		if err != nil || String(s, "type") != "integer" {
			return nil, fmt.Errorf("ID cursor parameter must be an integer")
		}
		paging = &IDPagination{Parameter: p.Name, IDField: "transaction_id", Inclusive: true}
		if p.Name == "last_mail_id" {
			paging.IDField, paging.Inclusive = "mail_id", false
		}
	}
	if paging == nil {
		return nil, nil
	}
	response, _ := op.Responses["200"].(map[string]any)
	response, err := r.Resolve(response)
	if err != nil {
		return nil, err
	}
	content, _ := response["content"].(map[string]any)
	media, _ := content["application/json"].(map[string]any)
	schema, _ := media["schema"].(map[string]any)
	schema, err = r.Resolve(schema)
	if err != nil || String(schema, "type") != "array" {
		return nil, fmt.Errorf("ID pagination requires a documented array response")
	}
	items, _ := schema["items"].(map[string]any)
	items, err = r.Resolve(items)
	if err != nil || String(items, "type") != "object" {
		return nil, fmt.Errorf("ID pagination requires object records")
	}
	fields, _ := items["properties"].(map[string]any)
	id, _ := fields[paging.IDField].(map[string]any)
	id, err = r.Resolve(id)
	if err != nil || String(id, "type") != "integer" {
		return nil, fmt.Errorf("ID pagination requires a documented integer %s", paging.IDField)
	}
	// Mail's schema makes mail_id optional. Aggregation checks every record at
	// runtime and fails without partial output if it is absent.
	paging.IDSchema = id
	return paging, nil
}
