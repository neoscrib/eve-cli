package output

import (
	"encoding/json"
	"fmt"
	"github.com/neoscrib/eve-cli/internal/esi"
	"io"
)

func Write(w io.Writer, b []byte, format string, compact bool) error {
	if format == "raw" {
		_, e := w.Write(b)
		return e
	}
	if len(b) == 0 {
		b = []byte("null")
	}
	v, e := esi.Decode(b)
	if e != nil {
		return fmt.Errorf("response is not JSON; use --output raw")
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	switch format {
	case "json":
		if !compact {
			enc.SetIndent("", "  ")
		}
		return enc.Encode(v)
	case "jsonl":
		if a, ok := v.([]any); ok {
			for _, x := range a {
				if e := enc.Encode(x); e != nil {
					return e
				}
			}
			return nil
		}
		return enc.Encode(v)
	case "table", "md", "markdown":
		return WriteTable(w, b, TableOptions{Markdown: format != "table"})
	default:
		return fmt.Errorf("unsupported output %q; choose json, jsonl, table, md, raw", format)
	}
}
