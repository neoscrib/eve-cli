package agents

import (
	"strings"
	"testing"
)

func TestRankingProximityCorporationAndLowerHighsec(t *testing.T) {
	q, _ := ParseQuery(nil, true)
	near, far := 1, 10
	nearby := result(1, 3, .5, 3, true)
	nearby.Jumps = &near
	distant := result(2, 3, 1, 10, true)
	distant.Jumps = &far
	rows, _ := q.Select([]Result{distant, nearby})
	if rows[0].Agent.ID != 1 {
		t.Fatal("security/standing outweighed proximity")
	}
	distant.Jumps = &near
	rows, _ = q.Select([]Result{distant, nearby})
	if rows[0].Agent.ID != 1 {
		t.Fatal("1.0 security dominated otherwise equal high-sec agent")
	}
	distant.Eligibility.Corporation.Minimum = 2
	rows, _ = q.Select([]Result{nearby, distant})
	if rows[0].Agent.ID != 2 {
		t.Fatal("corporation relationship ignored")
	}
	higher := result(3, 4, 1, 7, true)
	higher.Jumps = &far
	rows, _ = q.Select([]Result{nearby, higher})
	if rows[0].Agent.Level != 4 {
		t.Fatal("level priority ignored")
	}
	nearby.Jumps = nil
	rows, _ = q.Select([]Result{nearby, distant})
	if rows[0].Agent.ID != 2 {
		t.Fatal("unknown route treated as zero")
	}
	if !strings.Contains(ExplainRecommendation(distant), "No profitability estimate") {
		t.Fatal("ranking explanation absent")
	}
}
func TestCorporationProgressionDoesNotPromiseFactionOrPersonalGains(t *testing.T) {
	c, _ := NewCharacter([]StandingRecord{{20, "npc_corp", 1}}, Skills{})
	c.CloneState = "omega"
	a := normal(2)
	a.ID = 31
	b := normal(3)
	b.ID = 32
	d := normal(4)
	d.ID = 33
	rows := []Result{{Agent: a, Eligibility: c.Evaluate(a)}, {Agent: b, Eligibility: c.Evaluate(b)}, {Agent: d, Eligibility: c.Evaluate(d)}}
	q, _ := ParseQuery([]string{"available=false"}, true)
	BuildProgression(rows, q)
	if rows[0].Progression.Level3 == nil || rows[0].Progression.Level3.CorporationGap != 2 || rows[0].Progression.Level4.CorporationGap != 4 {
		t.Fatal(rows[0].Progression)
	}
	if len(rows[1].Progression.TrainingAgents) != 1 || rows[1].Progression.TrainingAgents[0].AgentID != 31 {
		t.Fatal(rows[1].Progression)
	}
	c.Factions[10] = -3
	rows[1].Eligibility = c.Evaluate(b)
	BuildProgression(rows, q)
	if rows[1].Progression.CorporationGap != nil {
		t.Fatal("corp missions claimed to clear faction block")
	}
	advice := strings.Join(rows[1].Progression.Advice, " ")
	if !strings.Contains(advice, "regular missions do not directly increase faction standings") {
		t.Fatal(advice)
	}
	c.Factions[10] = 0
	c.Agents[32] = -3
	rows[1].Eligibility = c.Evaluate(b)
	BuildProgression(rows, q)
	if rows[1].Progression.CorporationGap != nil {
		t.Fatal("corp missions claimed to clear personal block")
	}
}

func TestPersonalMinimumAndPracticalCorporationAlternative(t *testing.T) {
	c, _ := NewCharacter([]StandingRecord{{20, "npc_corp", 2.8}, {30, "agent", 2.9}}, Skills{})
	target := normal(3)
	trainer := normal(2)
	trainer.ID = 31
	rows := []Result{{Agent: target, Eligibility: c.Evaluate(target)}, {Agent: trainer, Eligibility: c.Evaluate(trainer)}}
	q, _ := ParseQuery([]string{"available=false"}, false)
	BuildProgression(rows, q)
	p := rows[0].Progression
	if rows[0].Eligibility.GapSource != "agent" || p.CorporationGap == nil || *p.CorporationGap < .199999 || *p.CorporationGap > .200001 || len(p.TrainingAgents) != 1 {
		t.Fatal(rows[0])
	}
	if !strings.Contains(strings.Join(p.Advice, " "), "do not directly improve this target agent's personal standing") {
		t.Fatal(p.Advice)
	}
}
func TestProgressionHelpersRespectRadiusAndSecurityFilters(t *testing.T) {
	c, _ := NewCharacter([]StandingRecord{{20, "npc_corp", 1}}, Skills{})
	target := normal(3)
	trainer := normal(2)
	trainer.ID = 31
	trainer.Security = ptr(.2)
	a, b := 1, 2
	rows := []Result{{Agent: target, Eligibility: c.Evaluate(target), Jumps: &a}, {Agent: trainer, Eligibility: c.Evaluate(trainer), Jumps: &b}}
	q, _ := ParseQuery([]string{"available=false", "security_min=0.5"}, false)
	BuildProgression(rows, q)
	if len(rows[0].Progression.TrainingAgents) != 0 {
		t.Fatal("ignored security filter")
	}
	q, _ = ParseQuery([]string{"available=false", "jumps=1"}, false)
	BuildProgression(rows, q)
	if len(rows[0].Progression.TrainingAgents) != 0 {
		t.Fatal("ignored radius")
	}
}
func TestLowerHighSecIsLatePreferenceAndRankingIsDeterministic(t *testing.T) {
	q, _ := ParseQuery(nil, true)
	a := result(1, 3, .46, 5, true)
	b := result(2, 3, 1, 5, true)
	low := result(3, 3, .2, 5, true)
	for _, input := range [][]Result{{b, low, a}, {a, b, low}, {low, a, b}} {
		selected, _ := q.Select(input)
		if selected[0].Agent.ID != 1 || selected[1].Agent.ID != 2 || selected[2].Agent.ID != 3 {
			t.Fatal(selected)
		}
	}
	distance := 2
	a.Jumps = &distance
	b.Jumps = &distance
	higherCorp := result(4, 3, 1, 5, true)
	higherCorp.Jumps = &distance
	higherCorp.Eligibility.Corporation.Minimum = 4
	selected, _ := q.Select([]Result{a, higherCorp})
	if selected[0].Agent.ID != 4 {
		t.Fatal("security reward preference outweighed useful corporation standings")
	}
}

func TestCorporationRecoveryOnlyClearsItsBlockWhenFactionAlreadyQualifies(t *testing.T) {
	c, _ := NewCharacter([]StandingRecord{{10, "faction", 5}, {20, "npc_corp", -2}}, Skills{})
	target := normal(3)
	trainer := normal(1)
	trainer.ID = 31
	rows := []Result{{Agent: target, Eligibility: c.Evaluate(target)}, {Agent: trainer, Eligibility: c.Evaluate(trainer)}}
	q, _ := ParseQuery([]string{"available=false"}, false)
	BuildProgression(rows, q)
	p := rows[0].Progression
	if p.CorporationGap == nil || *p.CorporationGap != 0 || !p.CorporationGapExclusive || p.CorporationTarget == nil || *p.CorporationTarget != -2 || len(p.TrainingAgents) != 1 {
		t.Fatal(p)
	}
	if rows[1].Progression.Level3 == nil || !rows[1].Progression.Level3.CorporationGapExclusive {
		t.Fatal(rows[1].Progression)
	}
}
