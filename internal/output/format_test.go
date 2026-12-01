package output

import (
	"bytes"
	"strings"
	"testing"
)

func TestFormats(t *testing.T) {
	for _, tt := range []struct {
		format, input, want string
		compact             bool
	}{{"json", `{"id":9223372036854775807}`, "{\n  \"id\": 9223372036854775807\n}\n", false}, {"json", `[1,2]`, "[1,2]\n", true}, {"jsonl", `[{"id":1},{"id":2}]`, "{\"id\":1}\n{\"id\":2}\n", false}, {"raw", "plain text", "plain text", false}, {"json", "", "null\n", true}} {
		t.Run(tt.format+tt.input, func(t *testing.T) {
			var b bytes.Buffer
			if e := Write(&b, []byte(tt.input), tt.format, tt.compact); e != nil {
				t.Fatal(e)
			}
			if b.String() != tt.want {
				t.Fatalf("got %q want %q", b.String(), tt.want)
			}
		})
	}
}
func TestInvalidJSON(t *testing.T) {
	var b bytes.Buffer
	if e := Write(&b, []byte("not json"), "json", false); e == nil || b.Len() != 0 {
		t.Fatalf("%q %v", b.String(), e)
	}
}
func TestTable(t *testing.T) {
	var b bytes.Buffer
	if e := Write(&b, []byte(`[{"name":"A","id":3}]`), "table", false); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(b.String(), "ID") || !strings.Contains(b.String(), "Name") {
		t.Fatal(b.String())
	}
}
