package agents

import "math"

type StandingChange struct {
	Source    string  `json:"source"`
	From      float64 `json:"from_effective"`
	To        float64 `json:"target_effective"`
	Gap       float64 `json:"effective_improvement"`
	Exclusive bool    `json:"strictly_above_target"`
}
type GapPlan struct {
	Total              float64
	Exclusive          bool
	Source, Qualifying string
	Changes            []StandingChange
}

// planGap minimizes the total effective-standing improvement across all sources:
// every -2 blocker must be cleared AND one source must meet the level threshold.
// Strict inequalities are represented explicitly; the numeric total is an infimum.
func planGap(required float64, values map[string]float64) GapPlan {
	best := GapPlan{Total: math.Inf(1)}
	for _, target := range []string{"corporation", "faction", "agent"} {
		plan := GapPlan{Qualifying: target, Changes: []StandingChange{}}
		for _, source := range []string{"corporation", "faction", "agent"} {
			from := values[source]
			goal := -2.
			exclusive := true
			if source == target {
				goal = required
				exclusive = false
			}
			if from > goal || from == goal && !exclusive {
				continue
			}
			delta := math.Max(0, goal-from)
			plan.Total += delta
			plan.Exclusive = plan.Exclusive || exclusive
			plan.Changes = append(plan.Changes, StandingChange{source, from, goal, delta, exclusive})
		}
		plan.Source = target
		if len(plan.Changes) == 1 {
			plan.Source = plan.Changes[0].Source
		} else if len(plan.Changes) > 1 {
			plan.Source = "multiple"
		}
		if plan.Total < best.Total || (plan.Total == best.Total && best.Exclusive && !plan.Exclusive) {
			best = plan
		}
	}
	return best
}
func (e *Eligibility) analyzeGap() {
	minimum, maximum := map[string]float64{}, map[string]float64{}
	for _, s := range []struct {
		name     string
		standing Standing
	}{{"faction", e.Faction}, {"corporation", e.Corporation}, {"agent", e.Agent}} {
		minimum[s.name] = s.standing.Minimum
		maximum[s.name] = s.standing.Maximum
	}
	guaranteed := planGap(e.Required, minimum)
	possible := planGap(e.Required, maximum)
	e.Gap = guaranteed.Total
	e.GapExclusive = guaranteed.Exclusive
	e.GapMinimum = &possible.Total
	e.GapSource = guaranteed.Source
	e.QualifyingSource = guaranteed.Qualifying
	e.Changes = guaranteed.Changes
	e.GapStatus = "exact"
	if guaranteed.Total != possible.Total || guaranteed.Exclusive != possible.Exclusive {
		e.GapStatus = "bounded"
	}
	if len(guaranteed.Changes) > 0 {
		e.Improve = guaranteed.Source + " standing"
		if guaranteed.Source == "multiple" {
			e.Improve = "Clear each blocking standing and meet one qualifying threshold; see standing_changes"
		}
	}
}
