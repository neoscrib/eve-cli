package agents

import (
	"math"
	"strings"
	"testing"
)

func ptr(v float64) *float64 { return &v }
func normal(level int) Agent {
	pirate := false
	return Agent{ID: 30, Name: "Synthetic Agent", Level: level, Type: "BasicAgent", Division: "Security", CorporationID: 20, Corporation: "Synthetic Corp", FactionID: 10, Faction: "Caldari State", SystemID: 40, System: "Synthetic System", LocationID: 50, Location: "Synthetic Station", Security: ptr(.8), Pirate: &pirate}
}
func TestEffectiveStandings(t *testing.T) {
	nonpirate, pirate := false, true
	for _, tt := range []struct {
		name             string
		raw              *float64
		pirate           *bool
		skills           Skills
		minimum, maximum float64
		exact            bool
	}{{"Connections V", ptr(1), &nonpirate, Skills{Connections: 5}, 2.8, 2.8, true}, {"Diplomacy V", ptr(-5), &nonpirate, Skills{Diplomacy: 5}, -2, -2, true}, {"Diplomacy IV", ptr(-2), &pirate, Skills{Diplomacy: 4}, -.08, -.08, true}, {"Criminal Connections", ptr(1), &pirate, Skills{Connections: 5, CriminalConnections: 2}, 1.72, 1.72, true}, {"unrecorded", nil, &nonpirate, Skills{Connections: 5}, 0, 0, false}, {"recorded zero", ptr(0), &nonpirate, Skills{Connections: 5}, 0, 2, false}, {"unknown classification", ptr(1), nil, Skills{Connections: 5}, 1, 2.8, false}, {"unknown equal skills", ptr(1), nil, Skills{Connections: 5, CriminalConnections: 5}, 2.8, 2.8, true}} {
		t.Run(tt.name, func(t *testing.T) {
			got := Effective(tt.raw, tt.pirate, tt.skills)
			if math.Abs(got.Minimum-tt.minimum) > 1e-10 || math.Abs(got.Maximum-tt.maximum) > 1e-10 || (got.Effective != nil) != tt.exact {
				t.Fatalf("%+v", got)
			}
		})
	}
}
func TestThresholdsAndAnySourceAccess(t *testing.T) {
	for level, threshold := range map[int]float64{1: -10, 2: 1, 3: 3, 4: 5, 5: 7} {
		for _, source := range []string{"faction", "npc_corp", "agent"} {
			id := int64(10)
			if source == "npc_corp" {
				id = 20
			}
			if source == "agent" {
				id = 30
			}
			c, e := NewCharacter([]StandingRecord{{id, source, threshold}}, Skills{})
			if e != nil {
				t.Fatal(e)
			}
			c.CloneState = "omega"
			got := c.Evaluate(normal(level))
			if got.Available == nil || !*got.Available || got.Required != threshold {
				t.Fatalf("level %d source %s: %+v", level, source, got)
			}
		}
	}
}
func TestNegativeBlocksAndLevelOneException(t *testing.T) {
	for _, source := range []string{"faction", "npc_corp", "agent"} {
		id := int64(10)
		if source == "npc_corp" {
			id = 20
		}
		if source == "agent" {
			id = 30
		}
		records := []StandingRecord{{10, "faction", 10}, {20, "npc_corp", 10}, {30, "agent", 10}}
		for i := range records {
			if records[i].FromID == id {
				records[i].Standing = -2
			}
		}
		c, _ := NewCharacter(records, Skills{})
		e := c.Evaluate(normal(4))
		if e.Available == nil || *e.Available || !strings.Contains(e.Reason, "at or below -2") {
			t.Fatal(e)
		}
		e = c.Evaluate(normal(1))
		if e.Available == nil || !*e.Available {
			t.Fatal(e)
		}
	}
	c, _ := NewCharacter([]StandingRecord{{10, "faction", 5}, {20, "npc_corp", -2}}, Skills{Diplomacy: 1})
	c.CloneState = "omega"
	if e := c.Evaluate(normal(4)); e.Available == nil || !*e.Available {
		t.Fatal(e)
	}
}
func TestSpecialAndMissingAgentData(t *testing.T) {
	c, _ := NewCharacter(nil, Skills{})
	for _, kind := range []string{"ResearchAgent", "StorylineMissionAgent", "GenericStorylineMissionAgent", "CareerAgent", "EpicArcAgent", "FactionalWarfareAgent", "EventMissionAgent", "AuraAgent", "TutorialAgent", "HeraldryAgent", "CONCORDAgent", "UnknownFutureAgent"} {
		a := normal(1)
		a.Type = kind
		e := c.Evaluate(a)
		if e.Available != nil || e.Status != "indeterminate" {
			t.Fatal(kind, e)
		}
	}
	a := normal(1)
	a.Location = ""
	if e := c.Evaluate(a); e.Available != nil {
		t.Fatal(e)
	}
	a = normal(1)
	a.EpicArc = true
	if e := c.Evaluate(a); e.Available != nil {
		t.Fatal(e)
	}
}
func TestMissingAndZeroDoNotGrantCertainAccess(t *testing.T) {
	c, _ := NewCharacter(nil, Skills{Connections: 5})
	e := c.Evaluate(normal(2))
	if e.Available == nil || *e.Available || e.Faction.Raw != nil || e.Faction.Effective != nil {
		t.Fatal(e)
	}
	c, _ = NewCharacter([]StandingRecord{{10, "faction", 0}}, Skills{Connections: 5})
	e = c.Evaluate(normal(2))
	if e.Available != nil || e.Faction.Raw == nil || *e.Faction.Raw != 0 {
		t.Fatal(e)
	}
	c, _ = NewCharacter([]StandingRecord{{10, "faction", 2}}, Skills{})
	e = c.Evaluate(normal(3))
	if e.Available == nil || *e.Available || e.Gap != 1 || e.Improve == "" {
		t.Fatal(e)
	}
}
func TestInvalidCharacterData(t *testing.T) {
	for _, records := range [][]StandingRecord{{{10, "faction", 11}}, {{10, "unknown", 1}}, {{10, "faction", 1}, {10, "faction", 2}}} {
		if _, e := NewCharacter(records, Skills{}); e == nil {
			t.Fatal(records)
		}
	}
	if _, e := NewCharacter(nil, Skills{Connections: 6}); e == nil {
		t.Fatal("invalid skill accepted")
	}
}

func TestOmegaRestrictionIsNotInferredFromSkills(t *testing.T) {
	c, _ := NewCharacter([]StandingRecord{{10, "faction", 10}}, Skills{Connections: 5})
	e := c.Evaluate(normal(4))
	if e.Available != nil || !e.RequiresOmega {
		t.Fatal(e)
	}
	c.CloneState = "alpha"
	e = c.Evaluate(normal(4))
	if e.Available == nil || *e.Available {
		t.Fatal(e)
	}
	c.CloneState = "omega"
	e = c.Evaluate(normal(4))
	if e.Available == nil || !*e.Available {
		t.Fatal(e)
	}
}
