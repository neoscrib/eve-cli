package cli

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"

	"github.com/neoscrib/eve-cli/internal/esi"
	"github.com/neoscrib/eve-cli/internal/spec"
	"github.com/spf13/cobra"
)

func positiveID(value string) (int64, error) {
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("expected a positive 64-bit integer ID")
	}
	return id, nil
}

func paginateID(cmd *cobra.Command, c *esi.Client, req esi.Request, first esi.Response, o *options, r *spec.Registry, paging *spec.IDPagination, render ...func([]byte) error) error {
	u, err := url.Parse(req.URL)
	if err != nil || !esi.Trusted(u) {
		return fmt.Errorf("invalid ID pagination request URL")
	}
	var boundary int64
	if value := u.Query().Get(paging.Parameter); value != "" {
		boundary, err = positiveID(value)
		if err != nil {
			return err
		}
	}
	seen := map[int64]bool{}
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
		value, err := esi.Decode(response.Body)
		if err != nil {
			return fmt.Errorf("ID page %d contains invalid JSON; no partial output emitted", page)
		}
		records, ok := value.([]any)
		if !ok {
			return fmt.Errorf("ID page %d is not an array; no partial output emitted", page)
		}
		if len(records) == 0 {
			return writePaginated(cmd, o, all, render...)
		}
		var next int64
		for _, raw := range records {
			record, ok := raw.(map[string]any)
			if !ok {
				return fmt.Errorf("ID page %d contains a non-object record; no partial output emitted", page)
			}
			number, ok := record[paging.IDField].(json.Number)
			id, err := positiveID(number.String())
			if !ok || err != nil || esi.Validate(r, paging.IDSchema, number) != nil {
				return fmt.Errorf("ID page %d contains a missing or invalid %s; no partial output emitted", page, paging.IDField)
			}
			if boundary != 0 && (id > boundary || (!paging.Inclusive && id == boundary)) {
				return fmt.Errorf("ID page %d contains records outside its requested boundary; no partial output emitted", page)
			}
			if next == 0 || id < next {
				next = id
			}
			if !seen[id] {
				seen[id] = true
				all = append(all, record)
			}
		}
		// CCP's from-ID contract includes the boundary in the response; a
		// singleton boundary is its terminal page. Empty pages also terminate,
		// allowing endpoints that return an exclusive boundary to finish safely.
		if paging.Inclusive && boundary != 0 && len(records) == 1 && next == boundary {
			return writePaginated(cmd, o, all, render...)
		}
		if boundary != 0 && next >= boundary {
			return fmt.Errorf("ID pagination cursor did not advance; no partial output emitted")
		}
		if page >= o.maxPages {
			return fmt.Errorf("ID pagination exceeds --max-pages %d; no partial output emitted", o.maxPages)
		}
		boundary = next
		query := u.Query()
		query.Set(paging.Parameter, strconv.FormatInt(next, 10))
		u.RawQuery = query.Encode()
		req.URL = u.String()
		response, err = c.Do(cmd.Context(), req, o.noCache)
		if err != nil {
			return fmt.Errorf("ID pagination failed on page %d: %w; no partial output emitted", page+1, err)
		}
	}
}
