package output

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/mattn/go-runewidth"
	"github.com/neoscrib/eve-cli/internal/esi"
	"github.com/neoscrib/eve-cli/internal/names"
)

// TableOptions applies presentation enrichment without modifying API response bytes.
type TableOptions struct {
	Columns     []string
	Markdown    bool
	ScalarField string
	Resolve     func(context.Context, []names.Key) (map[names.Key]string, error)
	Context     context.Context
}

var camelBoundary = regexp.MustCompile(`([a-z0-9])([A-Z])`)
var acronymBoundary = regexp.MustCompile(`([A-Z])([A-Z][a-z])`)

func FriendlyName(key string) string {
	key = camelBoundary.ReplaceAllString(acronymBoundary.ReplaceAllString(key, "${1} ${2}"), "${1} ${2}")
	parts := strings.Fields(strings.NewReplacer("_", " ", ".", " ", "-", " ").Replace(key))
	for i, word := range parts {
		switch strings.ToLower(word) {
		case "id", "ids", "sp", "isk", "npc", "lp", "url", "au", "dps", "ehp", "hp":
			parts[i] = strings.ToUpper(word)
		default:
			r := []rune(strings.ToLower(word))
			if len(r) > 0 {
				r[0] = unicode.ToUpper(r[0])
			}
			parts[i] = string(r)
		}
	}
	return strings.Join(parts, " ")
}
func tableRows(v any, scalarField string) []map[string]any {
	if scalarField == "" {
		scalarField = "value"
	}
	if obj, ok := v.(map[string]any); ok {
		// A single array of objects is an unambiguous row set (e.g. character skills).
		arrayKey := ""
		arrays := 0
		for k, value := range obj {
			if a, ok := value.([]any); ok {
				arrays++
				objects := true
				for _, item := range a {
					if _, ok := item.(map[string]any); !ok {
						objects = false
						break
					}
				}
				if objects {
					arrayKey = k
				}
			}
		}
		if arrays == 1 && arrayKey != "" {
			rows := []map[string]any{}
			for _, item := range obj[arrayKey].([]any) {
				row := map[string]any{}
				for k, value := range obj {
					if k != arrayKey {
						row[k] = value
					}
				}
				for k, value := range item.(map[string]any) {
					if old, exists := row[k]; exists {
						row["parent."+k] = old
					}
					row[k] = value
				}
				rows = append(rows, row)
			}
			return rows
		}
		return []map[string]any{obj}
	}
	if a, ok := v.([]any); ok {
		rows := make([]map[string]any, 0, len(a))
		for _, item := range a {
			if obj, ok := item.(map[string]any); ok {
				rows = append(rows, obj)
			} else {
				rows = append(rows, map[string]any{scalarField: item})
			}
		}
		return rows
	}
	return []map[string]any{{scalarField: v}}
}
func walkIDs(v any, visit func(names.Key)) {
	switch obj := v.(type) {
	case map[string]any:
		keys := sortedKeys(obj)
		for _, field := range keys {
			value := obj[field]
			if k, ok := names.FieldKey(field, value, obj); ok {
				visit(k)
			}
			if array, ok := value.([]any); ok {
				for _, item := range array {
					if k, ok := names.FieldKey(field, item, obj); ok {
						visit(k)
					}
				}
			}
			walkIDs(value, visit)
		}
	case []any:
		for _, item := range obj {
			walkIDs(item, visit)
		}
	}
}
func sortedKeys(obj map[string]any) []string {
	keys := make([]string, 0, len(obj))
	for key := range obj {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
func display(v any, field string, row map[string]any, resolved map[names.Key]string) any {
	if k, ok := names.FieldKey(field, v, row); ok {
		if name, exists := resolved[k]; exists {
			return name + " (" + k.ID + ")"
		}
	}
	switch obj := v.(type) {
	case map[string]any:
		copy := map[string]any{}
		for k, value := range obj {
			copy[k] = display(value, k, obj, resolved)
		}
		return copy
	case []any:
		copy := make([]any, len(obj))
		for i, value := range obj {
			copy[i] = display(value, field, row, resolved)
		}
		return copy
	}
	return v
}

// Terminal control characters in API-supplied names and values cannot alter the layout.
func safeCell(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if unicode.IsControl(r) {
				b.WriteString(strconv.QuoteRuneToASCII(r)[1 : len(strconv.QuoteRuneToASCII(r))-1])
			} else {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}
func WriteTable(w io.Writer, b []byte, o TableOptions) error {
	if len(b) == 0 {
		b = []byte("null")
	}
	v, e := esi.Decode(b)
	if e != nil {
		return fmt.Errorf("response is not JSON; use --output raw")
	}
	rows := tableRows(v, o.ScalarField)
	if len(rows) == 0 {
		_, e = fmt.Fprintln(w, "(no rows)")
		return e
	}
	columns := map[string]any{}
	for _, row := range rows {
		for k := range row {
			columns[k] = nil
		}
	}
	keys := sortedKeys(columns)
	if len(o.Columns) > 0 {
		keys = append([]string(nil), o.Columns...)
	}
	resolved := map[names.Key]string{}
	if o.Resolve != nil {
		ids := []names.Key{}
		seen := map[names.Key]bool{}
		for _, row := range rows {
			walkIDs(row, func(k names.Key) {
				if !seen[k] && len(ids) < 10000 {
					ids = append(ids, k)
					seen[k] = true
				}
			})
		}
		if len(ids) > 0 {
			ctx := o.Context
			if ctx == nil {
				ctx = context.Background()
			}
			resolved, e = o.Resolve(ctx, ids)
			if e != nil {
				return e
			}
		}
	}

	if len(keys) == 0 {
		_, e = fmt.Fprintln(w, "(no rows)")
		return e
	}
	rendered := [][]string{}
	writeRow := func(cells []string) error {
		for i, cell := range cells {
			if o.Markdown {
				cells[i] = markdownCell(cell)
			} else {
				cells[i] = safeCell(cell)
			}
		}
		rendered = append(rendered, cells)
		return nil
	}
	headings := make([]string, len(keys))
	for i, key := range keys {
		headings[i] = FriendlyName(key)
	}
	if e = writeRow(headings); e != nil {
		return e
	}
	for _, row := range rows {
		cells := make([]string, len(keys))
		for i, key := range keys {
			value := display(row[key], key, row, resolved)
			if str, ok := value.(string); ok {
				cells[i] = str
			} else if value != nil {
				encoded, err := json.Marshal(value)
				if err != nil {
					return err
				}
				cells[i] = string(encoded)
			}
		}
		if e = writeRow(cells); e != nil {
			return e
		}
	}

	// Measure rendered cells, including Markdown escapes, by display width rather
	// than byte length so Unicode names do not shift subsequent columns.
	width := runewidth.NewCondition()
	width.EastAsianWidth = false
	widths := make([]int, len(keys))
	if o.Markdown {
		for i := range widths {
			widths[i] = 3
		}
	}
	for _, row := range rendered {
		for i, cell := range row {
			if n := width.StringWidth(cell); n > widths[i] {
				widths[i] = n
			}
		}
	}
	emit := func(row []string) error {
		padded := make([]string, len(row))
		for i, cell := range row {
			padded[i] = cell
			if o.Markdown || i < len(row)-1 {
				padded[i] += strings.Repeat(" ", widths[i]-width.StringWidth(cell))
			}
		}
		line := strings.Join(padded, "  ")
		if o.Markdown {
			line = "| " + strings.Join(padded, " | ") + " |"
		}
		_, err := fmt.Fprintln(w, line)
		return err
	}
	for i, row := range rendered {
		if e = emit(row); e != nil {
			return e
		}
		if i == 0 && o.Markdown {
			separator := make([]string, len(widths))
			for j, n := range widths {
				separator[j] = strings.Repeat("-", n)
			}
			if e = emit(separator); e != nil {
				return e
			}
		}
	}
	return nil
}

// Escape Markdown syntax and raw HTML so API values stay literal table cells.
func markdownCell(s string) string {
	s = html.EscapeString(safeCell(s))
	return strings.NewReplacer("\\", "\\\\", "|", "\\|", "*", "\\*", "_", "\\_", "`", "\\`", "[", "\\[", "]", "\\]", "~", "\\~").Replace(s)
}
