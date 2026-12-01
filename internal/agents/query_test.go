package agents

import (
	"testing"
)

func result(id int64, level int, security, standing float64, available bool) Result {
	a := normal(level)
	a.ID = id
	a.Security = ptr(security)
	return Result{Agent: a, Eligibility: Eligibility{Available: &available, Status: "available", Best: standing}}
}
func TestFilteringAndRanking(t *testing.T) {
	q, e := ParseQuery([]string{"level=3", "division=security", "corporation=Synthetic Corp", "security_min=0.5", "standing_min=1", "limit=1"}, false)
	if e != nil {
		t.Fatal(e)
	}
	rows := []Result{result(1, 3, .8, 3, true), result(2, 4, .9, 5, true), result(3, 3, .2, 3, true), result(4, 3, .9, 3, false)}
	selected, total := q.Select(rows)
	if total != 1 || len(selected) != 1 || selected[0].Agent.ID != 1 {
		t.Fatal(selected, total)
	}
	q, _ = ParseQuery([]string{"available=false", "offset=1", "limit=2"}, true)
	selected, total = q.Select(rows)
	if total != 4 || len(selected) != 2 || selected[0].Agent.ID != 1 || selected[1].Agent.ID != 3 {
		t.Fatal(selected, total)
	}
	q, _ = ParseQuery([]string{"offset=100"}, false)
	selected, _ = q.Select(rows)
	if len(selected) != 0 {
		t.Fatal(selected)
	}
}
func TestBadFilters(t *testing.T) {
	for _, args := range [][]string{{"level=6"}, {"division=x", "division=y"}, {"jumps=-1"}, {"security_min=NaN"}, {"security_min=0.8", "security_max=0.4"}, {"standing_min=11"}, {"limit=0"}, {"sort=profit"}} {
		if _, e := ParseQuery(args, false); e == nil {
			t.Fatal(args)
		}
	}
}
