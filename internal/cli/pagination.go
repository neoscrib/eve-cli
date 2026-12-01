package cli

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"

	"github.com/neoscrib/eve-cli/internal/esi"
	"github.com/neoscrib/eve-cli/internal/output"
	"github.com/spf13/cobra"
)

const maxAggregateBytes = 64 << 20

func paginate(cmd *cobra.Command, c *esi.Client, req esi.Request, first esi.Response, o *options, render ...func([]byte) error) error {
	pages := 1
	if s := first.Header.Get("X-Pages"); s != "" {
		n, e := strconv.Atoi(s)
		if e != nil || n < 1 {
			return fmt.Errorf("invalid X-Pages response header")
		}
		pages = n
	}
	if pages > o.maxPages {
		return fmt.Errorf("pagination requires %d pages, exceeds --max-pages %d; no partial output emitted", pages, o.maxPages)
	}
	if len(first.Body) > maxAggregateBytes {
		return fmt.Errorf("aggregate response exceeds 64 MiB; no partial output emitted")
	}
	v, e := esi.Decode(first.Body)
	if e != nil {
		return e
	}
	all, ok := v.([]any)
	if !ok {
		return fmt.Errorf("pagination requires array responses")
	}
	totalBytes := len(first.Body)
	for page := 2; page <= pages; page++ {
		if err := cmd.Context().Err(); err != nil {
			return err
		}
		u, _ := url.Parse(req.URL)
		q := u.Query()
		q.Set("page", strconv.Itoa(page))
		u.RawQuery = q.Encode()
		req.URL = u.String()
		response, e := c.Do(cmd.Context(), req, o.noCache)
		if e != nil {
			return fmt.Errorf("pagination failed on page %d: %w; no partial output emitted", page, e)
		}
		totalBytes += len(response.Body)
		if totalBytes > maxAggregateBytes {
			return fmt.Errorf("aggregate response exceeds 64 MiB; no partial output emitted")
		}
		v, e := esi.Decode(response.Body)
		if e != nil {
			return e
		}
		a, ok := v.([]any)
		if !ok {
			return fmt.Errorf("page %d is not an array", page)
		}
		all = append(all, a...)
	}
	return writePaginated(cmd, o, all, render...)
}

func writePaginated(cmd *cobra.Command, o *options, all []any, render ...func([]byte) error) error {
	if err := cmd.Context().Err(); err != nil {
		return err
	}
	b, e := json.Marshal(all)
	if e != nil {
		return e
	}
	if len(b) > maxAggregateBytes {
		return fmt.Errorf("aggregate response exceeds 64 MiB; no partial output emitted")
	}
	if len(render) > 0 {
		return render[0](b)
	}
	return output.Write(cmd.OutOrStdout(), b, o.format, o.compact)
}
