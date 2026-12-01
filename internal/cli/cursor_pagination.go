package cli

import (
	"encoding/json"
	"fmt"
	"net/url"

	"github.com/neoscrib/eve-cli/internal/esi"
	"github.com/neoscrib/eve-cli/internal/spec"
	"github.com/spf13/cobra"
)

type paginationPlan struct {
	cursor    *spec.CursorPagination
	id        *spec.IDPagination
	direction string
}

func preparePagination(r *spec.Registry, op spec.Operation, pairs []esi.Pair, o *options) (paginationPlan, error) {
	if op.Method != "GET" {
		return paginationPlan{}, fmt.Errorf("pagination requires GET")
	}
	hasPage := false
	for _, p := range op.Parameters {
		if p.In == "query" && p.Name == "page" {
			hasPage = true
		}
	}
	if hasPage {
		for _, p := range pairs {
			if (p.Key == "page" || p.Key == "query.page") && p.Value != "1" {
				return paginationPlan{}, fmt.Errorf("--all-pages must start at page 1")
			}
		}
		if o.page > 1 {
			return paginationPlan{}, fmt.Errorf("--all-pages must start at page 1")
		}
		return paginationPlan{}, nil
	}
	cursor, err := r.CursorPagination(op)
	if err != nil {
		return paginationPlan{}, fmt.Errorf("automatic cursor pagination unsupported for %s: %w; use a single-page request", op.ID, err)
	}
	if cursor == nil {
		id, err := r.IDPagination(op)
		if err != nil {
			return paginationPlan{}, fmt.Errorf("automatic ID pagination unsupported for %s: %w; use a single-page request", op.ID, err)
		}
		if id == nil {
			return paginationPlan{}, fmt.Errorf("operation does not document supported automatic pagination; use eve api describe %s", op.ID)
		}
		if o.page != 0 {
			return paginationPlan{}, fmt.Errorf("--page cannot be used with ID pagination")
		}
		for _, p := range pairs {
			if p.Key == id.Parameter || p.Key == "query."+id.Parameter {
				if _, err := positiveID(p.Value); err != nil {
					return paginationPlan{}, fmt.Errorf("%s must be a positive 64-bit integer for automatic pagination", id.Parameter)
				}
			}
		}
		return paginationPlan{id: id}, nil
	}
	if o.page != 0 {
		return paginationPlan{}, fmt.Errorf("--page cannot be used with cursor pagination")
	}
	positions := map[string]bool{}
	for _, p := range pairs {
		for _, name := range []string{"before", "after"} {
			if p.Key == name || p.Key == "query."+name {
				if p.Value == "" {
					return paginationPlan{}, fmt.Errorf("cursor positions must not be empty; omit them for an initial scan")
				}
				positions[name] = true
			}
		}
	}
	if positions["before"] && positions["after"] {
		return paginationPlan{}, fmt.Errorf("before and after are mutually exclusive")
	}
	direction := "before"
	if positions["after"] {
		direction = "after"
	}
	return paginationPlan{cursor: cursor, direction: direction}, nil
}

func paginateCursor(cmd *cobra.Command, c *esi.Client, req esi.Request, first esi.Response, o *options, r *spec.Registry, plan paginationPlan, render ...func([]byte) error) error {
	u, err := url.Parse(req.URL)
	if err != nil || !esi.Trusted(u) {
		return fmt.Errorf("invalid cursor request URL")
	}
	seenPositions := map[string]bool{}
	if position := u.Query().Get(plan.direction); position != "" {
		seenPositions[position] = true
	}
	ids := map[string]int{}
	all := []any{}
	totalBytes := 0
	response := first
	for page := 1; ; page++ {
		if err := cmd.Context().Err(); err != nil {
			return err
		}
		totalBytes += len(response.Body)
		if totalBytes > maxAggregateBytes {
			return fmt.Errorf("aggregate response exceeds 64 MiB; no partial output emitted")
		}
		records, positions, err := decodeCursorPage(response.Body, plan.cursor.RecordsField)
		if err != nil {
			return fmt.Errorf("cursor page %d: %w; no partial output emitted", page, err)
		}
		if len(records) == 0 {
			return writePaginated(cmd, o, all, render...)
		}
		for _, raw := range records {
			record, ok := raw.(map[string]any)
			if !ok {
				return fmt.Errorf("cursor page %d contains a non-object record; no partial output emitted", page)
			}
			id, exists := record["id"]
			if !exists || id == "" || esi.Validate(r, plan.cursor.IDSchema, id) != nil {
				return fmt.Errorf("cursor page %d contains a missing or invalid record id; no partial output emitted", page)
			}
			key, err := json.Marshal(id)
			if err != nil {
				return err
			}
			if index, duplicate := ids[string(key)]; duplicate {
				if plan.direction == "after" {
					all[index] = record // Forward scans retain the newer version.
				}
				continue // Backward scans retain the first, newer version.
			}
			ids[string(key)] = len(all)
			all = append(all, record)
		}
		position := positions[plan.direction]
		if position == "" {
			return fmt.Errorf("cursor page %d has records but no %s cursor; no partial output emitted", page, plan.direction)
		}
		if seenPositions[position] {
			return fmt.Errorf("pagination cursor did not advance; no partial output emitted")
		}
		if page >= o.maxPages {
			return fmt.Errorf("cursor pagination exceeds --max-pages %d; no partial output emitted", o.maxPages)
		}
		seenPositions[position] = true
		query := u.Query()
		query.Del("before")
		query.Del("after")
		query.Set(plan.direction, position)
		u.RawQuery = query.Encode()
		req.URL = u.String()
		response, err = c.Do(cmd.Context(), req, o.noCache)
		if err != nil {
			return fmt.Errorf("cursor pagination failed on page %d: %w; no partial output emitted", page+1, err)
		}
	}
}

func decodeCursorPage(body []byte, field string) ([]any, map[string]string, error) {
	value, err := esi.Decode(body)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid JSON")
	}
	envelope, ok := value.(map[string]any)
	if !ok {
		return nil, nil, fmt.Errorf("expected a cursor object envelope")
	}
	for key := range envelope {
		if key != field && key != "cursor" {
			return nil, nil, fmt.Errorf("unexpected cursor envelope field; use a single-page request")
		}
	}
	records, ok := envelope[field].([]any)
	if !ok {
		return nil, nil, fmt.Errorf("expected the documented %s array", field)
	}
	positions := map[string]string{}
	if raw, present := envelope["cursor"]; present {
		cursor, ok := raw.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf("invalid cursor object")
		}
		for _, name := range []string{"before", "after"} {
			if raw, present := cursor[name]; present {
				position, ok := raw.(string)
				if !ok {
					return nil, nil, fmt.Errorf("cursor positions must be strings")
				}
				positions[name] = position
			}
		}
	}
	return records, positions, nil
}
