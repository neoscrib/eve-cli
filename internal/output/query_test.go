package output

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestQueryProjectionAndLargeIDs(t *testing.T) {
	for _, tt := range []struct{ query, input, want string }{{`map(select(.quantity > 1) | {type_id, quantity})`, `[{"type_id":34,"quantity":2},{"type_id":35,"quantity":1}]`, `[{"quantity":2,"type_id":34}]`}, {`.id + 1`, `{"id":9223372036854775807}`, `9223372036854775808`}, {`.[]`, `[1,2]`, `[1,2]`}, {`.[]`, `[1]`, `1`}, {`empty`, `{}`, `[]`}, {`.`, `{"id":9223372036854775807}`, `{"id":9223372036854775807}`}} {
		q, e := CompileQuery(tt.query)
		if e != nil {
			t.Fatal(e)
		}
		b, e := q.Apply(context.Background(), []byte(tt.input), time.Second)
		if e != nil || string(b) != tt.want {
			t.Fatalf("%s: %s %v", tt.query, b, e)
		}
	}
}
func TestQueryIsolationAndFailure(t *testing.T) {
	t.Setenv("EVE_SYNTHETIC_SECRET", "must-not-read")
	q, e := CompileQuery(`env`)
	if e != nil {
		t.Fatal(e)
	}
	b, e := q.Apply(context.Background(), []byte(`{}`), time.Second)
	if e != nil || string(b) != "{}" {
		t.Fatal(string(b), e)
	}
	if _, e = CompileQuery(`include "missing-file"; .`); e == nil {
		t.Fatal("modules enabled")
	}
	if _, e = CompileQuery(`.[`); e == nil {
		t.Fatal("bad syntax accepted")
	}
	q, _ = CompileQuery(`., error("synthetic error")`)
	if b, e = q.Apply(context.Background(), []byte(`{"id":1}`), time.Second); e == nil || b != nil {
		t.Fatal("partial query output", string(b), e)
	}
	q, _ = CompileQuery(`def f: f; f`)
	if _, e = q.Apply(context.Background(), []byte(`{}`), time.Millisecond); e == nil {
		t.Fatal("query ignored timeout")
	}
	q, _ = CompileQuery(`range(10001)`)
	if _, e = q.Apply(context.Background(), []byte(`{}`), time.Second); e == nil || !strings.Contains(e.Error(), "10000") {
		t.Fatal(e)
	}
}
func TestQueryOutputCanBeRenderedAsMarkdown(t *testing.T) {
	q, _ := CompileQuery(`[{Name: .name, ID: .id}]`)
	b, e := q.Apply(context.Background(), []byte(`{"name":"Synthetic","id":9223372036854775807}`), time.Second)
	if e != nil || !json.Valid(b) {
		t.Fatal(e)
	}
	var out strings.Builder
	if e = Write(&out, b, "md", false); e != nil || !strings.Contains(out.String(), "9223372036854775807") {
		t.Fatal(out.String(), e)
	}
}
