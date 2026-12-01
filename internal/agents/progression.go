package agents

import (
	"fmt"
	"math"
	"sort"
)

type AgentStep struct {
	AgentID  int64  `json:"agent_id"`
	Name     string `json:"agent_name"`
	Level    int    `json:"level"`
	Division string `json:"division"`
	System   string `json:"system_name"`
	Jumps    *int   `json:"jumps"`
}
type UnlockTarget struct {
	MinimumGapExclusive     bool    `json:"minimum_gap_exclusive"`
	CorporationTarget       float64 `json:"corporation_target_effective"`
	CorporationGapExclusive bool    `json:"corporation_gap_exclusive"`
	AgentStep
	MinimumGap     float64 `json:"minimum_effective_standing_gap"`
	CorporationGap float64 `json:"corporation_effective_standing_gap"`
	RequiresOmega  bool    `json:"requires_omega"`
}
type Progression struct {
	CorporationGapExclusive bool          `json:"corporation_gap_exclusive"`
	CorporationTarget       *float64      `json:"corporation_target_effective"`
	CorporationStanding     Standing      `json:"corporation_standing"`
	TrainingAgents          []AgentStep   `json:"accessible_corporation_agents"`
	Level3                  *UnlockTarget `json:"closest_level_3_corporation_goal"`
	Level4                  *UnlockTarget `json:"closest_level_4_corporation_goal"`
	CorporationGap          *float64      `json:"corporation_only_gap"`
	Advice                  []string      `json:"advice"`
}

func step(r Result) AgentStep {
	return AgentStep{r.Agent.ID, r.Agent.Name, r.Agent.Level, r.Agent.Division, r.Agent.System, r.Jumps}
}

// corporationGap is deliberately separate from the absolute minimum gap: running
// other agents' regular missions builds corporation standings, not a locked
// agent's personal standing or the faction standing. Any non-corp block precludes
// a corporation-only route to this target.
func corporationPlan(r Result) *StandingChange {
	e := r.Eligibility
	if e.GapStatus != "exact" || e.Corporation.Minimum != e.Corporation.Maximum || (e.Gap == 0 && !e.GapExclusive) || !r.Agent.Regular() {
		return nil
	}
	if e.Faction.Minimum <= -2 || e.Agent.Minimum <= -2 {
		return nil
	}
	target, exclusive := e.Required, false
	if e.Faction.Minimum >= e.Required || e.Agent.Minimum >= e.Required {
		target = -2
		exclusive = true
	}
	gap := math.Max(0, target-e.Corporation.Minimum)
	return &StandingChange{Source: "corporation", From: e.Corporation.Minimum, To: target, Gap: gap, Exclusive: exclusive}
}
func corporationGap(r Result) *float64 {
	plan := corporationPlan(r)
	if plan == nil {
		return nil
	}
	return &plan.Gap
}
func distance(r Result) int {
	if r.Jumps == nil {
		return math.MaxInt
	}
	return *r.Jumps
}
func availabilityRank(r Result) int {
	if r.Eligibility.Available == nil {
		return 2
	}
	if *r.Eligibility.Available {
		return 0
	}
	return 1
}
func (q Query) spatialMatch(r Result) bool {
	return q.MaxJumps == nil || (r.Jumps != nil && *r.Jumps <= *q.MaxJumps)
}

// BuildProgression uses the already fetched directory and standings; there are no
// per-agent requests and no projection of mission counts or faction gains.
func BuildProgression(results []Result, q Query) {
	contextQuery := q
	contextQuery.Level = 0
	contextQuery.IncludeUnavailable = true
	contextQuery.StandingMin = nil
	contextQuery.StandingMax = nil
	available := map[int64][]int{}
	type goalKey struct {
		corp     int64
		division string
		level    int
	}
	goals := map[goalKey]int{}
	for i, r := range results {
		if !contextQuery.Match(r) || !r.Agent.Regular() || r.RouteStatus == "unreachable" || r.RouteStatus == "destination_unknown" {
			continue
		}
		if availabilityRank(r) == 0 {
			available[r.Agent.CorporationID] = append(available[r.Agent.CorporationID], i)
		}
		gap := corporationGap(r)
		if availabilityRank(r) != 1 || gap == nil || (*gap == 0 && !corporationPlan(r).Exclusive) || (r.Agent.Level != 3 && r.Agent.Level != 4) {
			continue
		}
		key := goalKey{r.Agent.CorporationID, r.Agent.Division, r.Agent.Level}
		old, ok := goals[key]
		if !ok {
			goals[key] = i
			continue
		}
		oldGap := corporationGap(results[old])
		if *gap < *oldGap || (*gap == *oldGap && (distance(r) < distance(results[old]) || (distance(r) == distance(results[old]) && r.Agent.ID < results[old].Agent.ID))) {
			goals[key] = i
		}
	}
	for _, ids := range available {
		sort.Slice(ids, func(i, j int) bool {
			a, b := results[ids[i]], results[ids[j]]
			if a.Agent.Level != b.Agent.Level {
				return a.Agent.Level > b.Agent.Level
			}
			if distance(a) != distance(b) {
				return distance(a) < distance(b)
			}
			return a.Agent.ID < b.Agent.ID
		})
	}
	for i := range results {
		r := &results[i]
		p := &Progression{CorporationStanding: r.Eligibility.Corporation, TrainingAgents: []AgentStep{}, Advice: []string{}, CorporationGap: corporationGap(*r)}
		if plan := corporationPlan(*r); plan != nil {
			p.CorporationGapExclusive = plan.Exclusive
			p.CorporationTarget = &plan.To
		}

		if !r.Agent.Regular() {
			p.Advice = append(p.Advice, "Special-agent requirements cannot be inferred as an ordinary corporation progression path")
			r.Progression = p
			continue
		}
		for _, id := range available[r.Agent.CorporationID] {
			a := results[id]
			if a.Agent.ID == r.Agent.ID {
				continue
			}
			p.TrainingAgents = append(p.TrainingAgents, step(a))
			if len(p.TrainingAgents) == 3 {
				break
			}
		}
		for _, level := range []int{3, 4} {
			if id, ok := goals[goalKey{r.Agent.CorporationID, r.Agent.Division, level}]; ok {
				target := results[id]
				gap := corporationGap(target)
				goal := &UnlockTarget{MinimumGapExclusive: target.Eligibility.GapExclusive, CorporationTarget: corporationPlan(target).To, CorporationGapExclusive: corporationPlan(target).Exclusive, AgentStep: step(target), MinimumGap: target.Eligibility.Gap, CorporationGap: *gap, RequiresOmega: level >= 4}
				if level == 3 {
					p.Level3 = goal
				} else {
					p.Level4 = goal
				}
			}
		}
		if p.CorporationGap != nil && (*p.CorporationGap > 0 || p.CorporationGapExclusive) && len(p.TrainingAgents) > 0 {
			qualifier := "at least"
			if p.CorporationGapExclusive {
				qualifier = "strictly above"
			}
			p.Advice = append(p.Advice, fmt.Sprintf("Accessible agents in this corporation can build corporation standing to %s %.4g effective; corporation-only gap %.4g (exclusive=%t)", qualifier, *p.CorporationTarget, *p.CorporationGap, p.CorporationGapExclusive))
		}
		for _, change := range r.Eligibility.Changes {
			if change.Source == "agent" {
				p.Advice = append(p.Advice, "Other agents' regular missions do not directly improve this target agent's personal standing; consider the corporation route where feasible")
			}
			if change.Source == "faction" {
				p.Advice = append(p.Advice, "Faction improvement is a separate storyline or other faction-reward mechanism; regular missions do not directly increase faction standings")
			}
		}
		if r.Agent.Level >= 4 {
			p.Advice = append(p.Advice, "Level 4 access also requires Omega; standing improvement alone does not establish subscription eligibility")
		}
		if p.Level3 != nil || p.Level4 != nil {
			p.Advice = append(p.Advice, "This corporation has a nearby-in-standing Level 3/4 progression target; regular missions build corporation standings, storyline progression is separate")
		}
		r.Progression = p
	}
}
func usefulCorpStanding(r Result) float64 {
	return math.Min(5, math.Max(0, r.Eligibility.Corporation.Minimum))
}
func progressionGap(r Result) float64 {
	if r.Progression == nil {
		return math.Inf(1)
	}
	gap := math.Inf(1)
	if r.Progression.Level3 != nil && r.Agent.Level < 3 {
		gap = math.Min(gap, r.Progression.Level3.CorporationGap)
	}
	if r.Progression.Level4 != nil && r.Agent.Level < 4 {
		gap = math.Min(gap, r.Progression.Level4.CorporationGap)
	}
	return gap
}

// Security is a late tie-breaker, not a dominant score. Prefer high-sec, then
// lower true security within high-sec as a reward-potential preference only.
func securityPreference(a Agent) (int, float64) {
	if a.Security == nil {
		return 3, 0
	}
	s := *a.Security
	if s >= .45 {
		return 0, s
	}
	if s > 0 {
		return 1, -s
	}
	return 2, -s
}
func standingGapRank(r Result) int {
	e := r.Eligibility
	if e.Available != nil && !*e.Available && e.GapStatus == "exact" && (e.Gap > 0 || e.GapExclusive) {
		return 0
	}
	if e.Available != nil && !*e.Available && e.GapStatus == "bounded" {
		return 1
	}
	if availabilityRank(r) == 0 {
		return 2
	}
	if e.Available != nil {
		return 3
	}
	return 4
}

func ExplainRecommendation(r Result) string {
	proximity := "distance unknown"
	if r.Jumps != nil {
		proximity = fmt.Sprintf("%d stargate jumps", *r.Jumps)
	} else if r.RouteStatus == "unreachable" {
		proximity = "no stargate route"
	}
	security := "security unknown"
	if r.Agent.Security != nil {
		security = fmt.Sprintf("security %.3f (late tie-breaker only)", *r.Agent.Security)
	}
	progress := ""
	if p := progressionGap(r); !math.IsInf(p, 1) {
		progress = fmt.Sprintf("; corporation progression gap %.4g", p)
	}
	return fmt.Sprintf("%s; level %d; %s; corporation effective standing at least %.4g%s; %s. Ranking: access, level, proximity, corporation continuity/progression, then security preference. No profitability estimate.", r.Eligibility.Status, r.Agent.Level, proximity, r.Eligibility.Corporation.Minimum, progress, security)
}
