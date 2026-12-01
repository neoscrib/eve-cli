package output

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/mattn/go-runewidth"
	"github.com/neoscrib/eve-cli/internal/names"
)

func TestFriendlyNames(t *testing.T) {
	for key, want := range map[string]string{"type_id": "Type ID", "total_sp": "Total SP", "operationId": "Operation ID", "corporation_id": "Corporation ID", "parent.type_id": "Parent Type ID", "isk_per_hour": "ISK Per Hour"} {
		if got := FriendlyName(key); got != want {
			t.Errorf("%s: got %s want %s", key, got, want)
		}
	}
}
func TestTableNamesAndNestedSkills(t *testing.T) {
	input := []byte(`{"skills":[{"skill_id":34,"trained_skill_level":5}],"total_sp":9223372036854775807}`)
	original := append([]byte(nil), input...)
	var out bytes.Buffer
	calls := 0
	e := WriteTable(&out, input, TableOptions{Resolve: func(_ context.Context, keys []names.Key) (map[names.Key]string, error) {
		calls++
		if len(keys) != 1 || keys[0] != (names.Key{Kind: "inventory_type", ID: "34"}) {
			t.Fatal(keys)
		}
		return map[names.Key]string{keys[0]: "Synthetic Skill"}, nil
	}})
	if e != nil || calls != 1 {
		t.Fatal(e)
	}
	text := out.String()
	for _, want := range []string{"Skill ID", "Trained Skill Level", "Total SP", "Synthetic Skill (34)", "9223372036854775807"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in %s", want, text)
		}
	}
	if !bytes.Equal(input, original) {
		t.Fatal("API response mutated")
	}
	var jsonOut bytes.Buffer
	if e := Write(&jsonOut, input, "json", true); e != nil || !json.Valid(jsonOut.Bytes()) || strings.Contains(jsonOut.String(), "Synthetic") {
		t.Fatal("JSON modified")
	}
}
func TestTableLookupFallbackAndScalars(t *testing.T) {
	var out bytes.Buffer
	e := WriteTable(&out, []byte(`[34,35]`), TableOptions{ScalarField: "type_id", Resolve: func(context.Context, []names.Key) (map[names.Key]string, error) {
		return map[names.Key]string{{Kind: "inventory_type", ID: "34"}: "Tritanium"}, nil
	}})
	if e != nil || !strings.Contains(out.String(), "Tritanium (34)") || !strings.Contains(out.String(), "35") {
		t.Fatal(out.String(), e)
	}
}
func TestTableNoLookupForUnknownIDs(t *testing.T) {
	var out bytes.Buffer
	e := WriteTable(&out, []byte(`[{"item_id":123,"order_id":456}]`), TableOptions{Resolve: func(context.Context, []names.Key) (map[names.Key]string, error) {
		t.Fatal("ambiguous IDs looked up")
		return nil, nil
	}})
	if e != nil {
		t.Fatal(e)
	}
}
func TestTableStringsAreReadableAndControlsEscaped(t *testing.T) {
	var out bytes.Buffer
	if e := WriteTable(&out, []byte("[{\"name\":\"Pilot\\n\\t\\u001b[31m\"}]"), TableOptions{}); e != nil {
		t.Fatal(e)
	}
	if strings.Contains(out.String(), "\x1b") || !strings.Contains(out.String(), `Pilot\n\t\x1b[31m`) {
		t.Fatal(out.String())
	}
	out.Reset()
	if e := WriteTable(&out, []byte(`[{"name":"普通の名前"}]`), TableOptions{}); e != nil || !strings.Contains(out.String(), "普通の名前") {
		t.Fatal(out.String(), e)
	}
}
func TestTableCancellationEmitsNothing(t *testing.T) {
	var out bytes.Buffer
	e := WriteTable(&out, []byte(`[{"type_id":34}]`), TableOptions{Resolve: func(context.Context, []names.Key) (map[names.Key]string, error) { return nil, context.Canceled }})
	if !errors.Is(e, context.Canceled) || out.Len() != 0 {
		t.Fatal(out.String(), e)
	}
}

func TestTableIDArrays(t *testing.T) {
	var out bytes.Buffer
	e := WriteTable(&out, []byte(`[{"type_ids":[34,35]}]`), TableOptions{Resolve: func(_ context.Context, keys []names.Key) (map[names.Key]string, error) {
		if len(keys) != 2 {
			t.Fatal(keys)
		}
		return map[names.Key]string{{Kind: "inventory_type", ID: "34"}: "Tritanium"}, nil
	}})
	if e != nil || !strings.Contains(out.String(), "Tritanium (34)") || !strings.Contains(out.String(), "35") {
		t.Fatal(out.String(), e)
	}
}

func TestTableTypedGroupArrays(t *testing.T) {
	var out bytes.Buffer
	e := WriteTable(&out, []byte(`{"group_id":18,"types":[34,35],"name":"Mineral"}`), TableOptions{Resolve: func(_ context.Context, keys []names.Key) (map[names.Key]string, error) {
		if len(keys) != 3 {
			t.Fatal(keys)
		}
		return map[names.Key]string{{Kind: "inventory_type", ID: "34"}: "Tritanium"}, nil
	}})
	if e != nil || !strings.Contains(out.String(), "Tritanium (34)") {
		t.Fatal(out.String(), e)
	}
}

func TestMarkdownTable(t *testing.T) {
	for _, format := range []string{"md", "markdown"} {
		var out bytes.Buffer
		e := Write(&out, []byte(`[{"type_id":34,"name":"Tritanium"}]`), format, false)
		want := "| Name      | Type ID |\n| --------- | ------- |\n| Tritanium | 34      |\n"
		if e != nil || out.String() != want {
			t.Fatalf("%s: %q %v", format, out.String(), e)
		}
	}
}
func TestMarkdownEscaping(t *testing.T) {
	var out bytes.Buffer
	e := Write(&out, []byte(`[{"a|b":"x|y *bold* <b>html</b> [link](url) \\ path\nnext"}]`), "md", false)
	if e != nil {
		t.Fatal(e)
	}
	for _, want := range []string{`A\|b`, `x\|y \*bold\*`, `&lt;b&gt;html&lt;/b&gt;`, `\[link\](url)`, `\\ path`, `\\nnext`} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q: %s", want, out.String())
		}
	}
	if strings.Count(out.String(), "\n") != 3 {
		t.Fatal("cell introduced a row")
	}
}
func TestMarkdownResolvedNames(t *testing.T) {
	var out bytes.Buffer
	e := WriteTable(&out, []byte(`[{"type_id":34}]`), TableOptions{Markdown: true, Resolve: func(context.Context, []names.Key) (map[names.Key]string, error) {
		return map[names.Key]string{{Kind: "inventory_type", ID: "34"}: "Synthetic | Type"}, nil
	}})
	if e != nil || out.String() != "| Type ID                |\n| ---------------------- |\n| Synthetic \\| Type (34) |\n" {
		t.Fatal(out.String(), e)
	}
}

func TestColumnWidthsUseUnicodeDisplayWidth(t *testing.T) {
	for _, format := range []string{"table", "md"} {
		var out bytes.Buffer
		if e := Write(&out, []byte(`[{"name":"普通の名前","quantity":1},{"name":"A","quantity":1000}]`), format, false); e != nil {
			t.Fatal(e)
		}
		lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
		want := -1
		for _, line := range lines {
			var prefix string
			if format == "md" {
				prefix = line[:strings.LastIndex(line, "|")]
			} else {
				pos := strings.LastIndex(line, "  ")
				if pos < 0 {
					t.Fatal(line)
				}
				prefix = line[:pos+2]
			}
			width := runewidth.StringWidth(prefix)
			if want < 0 {
				want = width
			}
			if width != want {
				t.Fatalf("%s columns do not align: %q", format, out.String())
			}
		}
	}
}

func TestStandingsNamesInTables(t *testing.T) {
	for _, markdown := range []bool{false, true} {
		var out bytes.Buffer
		e := WriteTable(&out, []byte(`[{"from_id":12345678,"from_type":"agent","standing":2.5},{"from_id":23456789,"from_type":"npc_corp","standing":1},{"from_id":34567890,"from_type":"faction","standing":0.5}]`), TableOptions{Markdown: markdown, Resolve: func(_ context.Context, keys []names.Key) (map[names.Key]string, error) {
			want := map[names.Key]string{{Kind: "character", ID: "12345678"}: "Synthetic Agent", {Kind: "corporation", ID: "23456789"}: "Synthetic Corp", {Kind: "faction", ID: "34567890"}: "Synthetic Faction"}
			if len(keys) != 3 {
				t.Fatal(keys)
			}
			for _, key := range keys {
				if _, ok := want[key]; !ok {
					t.Fatal("wrong standings domain", key)
				}
			}
			return want, nil
		}})
		if e != nil {
			t.Fatal(e)
		}
		for _, want := range []string{"From ID", "Synthetic Agent (12345678)", "Synthetic Corp (23456789)", "Synthetic Faction (34567890)"} {
			if !strings.Contains(out.String(), want) {
				t.Fatal(out.String())
			}
		}
	}
}
