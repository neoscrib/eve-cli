package agents

import (
	"math"
	"testing"
)

func TestMinimumMultiSourceStandingPlan(t *testing.T) {
	for _, tt := range []struct {
		name          string
		values        map[string]float64
		required, gap float64
		source        string
		exclusive     bool
		changes       int
	}{{"simple faction", map[string]float64{"faction": 2, "corporation": 1, "agent": 0}, 3, 1, "faction", false, 1}, {"all blocks must clear", map[string]float64{"faction": 7, "corporation": -3, "agent": -4}, 5, 3, "multiple", true, 2}, {"qualifier also blocks", map[string]float64{"faction": -4, "corporation": -3, "agent": -5}, 3, 11, "multiple", true, 3}, {"boundary is strict", map[string]float64{"faction": 7, "corporation": -2, "agent": 0}, 5, 0, "corporation", true, 1}, {"already qualified", map[string]float64{"faction": 6, "corporation": 0, "agent": 0}, 5, 0, "faction", false, 0}, {"tie favors corporation progression", map[string]float64{"faction": 1, "corporation": 1, "agent": 1}, 3, 2, "corporation", false, 1}} {
		t.Run(tt.name, func(t *testing.T) {
			p := planGap(tt.required, tt.values)
			if p.Total != tt.gap || p.Source != tt.source || p.Exclusive != tt.exclusive || len(p.Changes) != tt.changes {
				t.Fatal(p)
			}
		})
	}
}
func TestEvaluateAllBlocksAndModifiers(t *testing.T) {
	c, _ := NewCharacter([]StandingRecord{{10, "faction", 7}, {20, "npc_corp", -3}, {30, "agent", -4}}, Skills{})
	c.CloneState = "omega"
	e := c.Evaluate(normal(4))
	if e.Gap != 3 || !e.GapExclusive || e.GapSource != "multiple" || e.GapStatus != "exact" || len(e.Changes) != 2 {
		t.Fatal(e)
	}
	c.Skills.Diplomacy = 5
	e = c.Evaluate(normal(4))
	if e.Available == nil || !*e.Available || e.Gap != 0 {
		t.Fatal(e)
	}
	c, _ = NewCharacter([]StandingRecord{{10, "faction", 1}}, Skills{Connections: 5})
	e = c.Evaluate(normal(3))
	if math.Abs(e.Gap-.2) > 1e-9 || e.GapSource != "faction" {
		t.Fatal(e)
	}
	c, _ = NewCharacter([]StandingRecord{{10, "faction", 0}}, Skills{Connections: 5})
	e = c.Evaluate(normal(2))
	if e.Available != nil || e.GapStatus != "bounded" || e.GapMinimum == nil || *e.GapMinimum != 0 || e.Gap != 1 {
		t.Fatal(e)
	}
}
func TestStandingGapSortDoesNotPreferUnknownZero(t *testing.T) {
	c, _ := NewCharacter([]StandingRecord{{20, "npc_corp", 2.5}}, Skills{})
	locked := Result{Agent: normal(3), Eligibility: c.Evaluate(normal(3))}
	available := Result{Agent: normal(1), Eligibility: c.Evaluate(normal(1))}
	special := normal(3)
	special.Type = "ResearchAgent"
	unknown := Result{Agent: special, Eligibility: c.Evaluate(special)}
	q, _ := ParseQuery([]string{"available=false", "sort=standing-gap"}, false)
	selected, _ := q.Select([]Result{unknown, available, locked})
	if selected[0].Eligibility.Status != "unavailable" || selected[1].Eligibility.Status != "available" || selected[2].Eligibility.Status != "indeterminate" {
		t.Fatal(selected)
	}
}

func TestKnownUnavailableCanHaveBoundedGap(t *testing.T) {
	c, _ := NewCharacter([]StandingRecord{{10, "faction", 1}}, Skills{Connections: 5})
	a := normal(3)
	a.Pirate = nil
	e := c.Evaluate(a)
	if e.Available == nil || *e.Available || e.GapStatus != "bounded" || e.GapMinimum == nil || *e.GapMinimum < .199999 || *e.GapMinimum > .200001 || e.Gap != 2 {
		t.Fatal(e)
	}
}
