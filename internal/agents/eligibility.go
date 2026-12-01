package agents

import (
	"fmt"
	"math"
)

type StandingRecord struct {
	FromID   int64   `json:"from_id"`
	FromType string  `json:"from_type"`
	Standing float64 `json:"standing"`
}
type Skills struct {
	Connections         int `json:"connections"`
	Diplomacy           int `json:"diplomacy"`
	CriminalConnections int `json:"criminal_connections"`
}
type Standing struct {
	Raw       *float64 `json:"raw"`
	Effective *float64 `json:"effective"`
	Minimum   float64  `json:"minimum_effective"`
	Maximum   float64  `json:"maximum_effective"`
	Modifier  string   `json:"modifier"`
}
type Eligibility struct {
	GapStatus        string           `json:"standing_gap_status"`
	GapMinimum       *float64         `json:"minimum_standing_gap"`
	GapSource        string           `json:"standing_gap_source"`
	QualifyingSource string           `json:"qualifying_source"`
	Changes          []StandingChange `json:"standing_changes"`
	BestMaximum      float64          `json:"best_possible_standing"`
	RequiresOmega    bool             `json:"requires_omega"`
	GapExclusive     bool             `json:"standing_gap_exclusive,omitempty"`
	Available        *bool            `json:"available"`
	Status           string           `json:"status"`
	Required         float64          `json:"required_standing"`
	Faction          Standing         `json:"faction_standing"`
	Corporation      Standing         `json:"corporation_standing"`
	Agent            Standing         `json:"agent_standing"`
	Best             float64          `json:"best_standing"`
	BestSource       string           `json:"best_source"`
	Gap              float64          `json:"standing_gap"`
	Improve          string           `json:"improve"`
	Reason           string           `json:"reason"`
}
type Character struct {
	LocationSystemID               int64
	LocationStatus                 string
	CloneState                     string
	Factions, Corporations, Agents map[int64]float64
	Skills                         Skills
}

func NewCharacter(records []StandingRecord, skills Skills) (Character, error) {
	c := Character{Factions: map[int64]float64{}, Corporations: map[int64]float64{}, Agents: map[int64]float64{}, Skills: skills}
	for _, level := range []int{skills.Connections, skills.Diplomacy, skills.CriminalConnections} {
		if level < 0 || level > 5 {
			return c, fmt.Errorf("invalid active social skill level")
		}
	}
	for _, r := range records {
		if r.FromID <= 0 || math.IsNaN(r.Standing) || math.IsInf(r.Standing, 0) || r.Standing < -10 || r.Standing > 10 {
			return c, fmt.Errorf("invalid ESI standing record")
		}
		var target map[int64]float64
		switch r.FromType {
		case "faction":
			target = c.Factions
		case "npc_corp":
			target = c.Corporations
		case "agent":
			target = c.Agents
		default:
			return c, fmt.Errorf("unsupported ESI standing source %q", r.FromType)
		}
		if _, exists := target[r.FromID]; exists {
			return c, fmt.Errorf("duplicate ESI standing record")
		}
		target[r.FromID] = r.Standing
	}
	return c, nil
}
func boosted(base float64, level int) float64 { return base + (10-base)*.04*float64(level) }
func Effective(raw *float64, pirate *bool, skills Skills) Standing {
	s := Standing{Raw: raw, Modifier: "none"}
	if raw == nil {
		return s
	}
	base := *raw
	minimum, maximum := base, base
	if base < 0 {
		minimum = boosted(base, skills.Diplomacy)
		maximum = minimum
		s.Modifier = "Diplomacy"
	} else {
		low, high := skills.Connections, skills.CriminalConnections
		if pirate != nil {
			if *pirate {
				low = skills.CriminalConnections
				high = low
				s.Modifier = "Criminal Connections"
			} else {
				high = low
				s.Modifier = "Connections"
			}
		} else if low != high {
			s.Modifier = "Connections/Criminal Connections classification unknown"
		}
		if low > high {
			low, high = high, low
		}
		minimum = boosted(base, low)
		maximum = boosted(base, high)
		// CCP describes positive standings; recorded zero has conflicting published
		// descriptions. Keep the possible range rather than claiming access from it.
		if base == 0 {
			minimum = 0
			s.Modifier = "recorded zero: social-skill application uncertain"
		}
	}
	s.Minimum = minimum
	s.Maximum = maximum
	if minimum == maximum {
		value := minimum
		s.Effective = &value
	}
	return s
}
func lookup(m map[int64]float64, id int64) *float64 {
	if v, ok := m[id]; ok {
		return &v
	}
	return nil
}
func (c Character) Evaluate(a Agent) Eligibility {
	required := float64(2*a.Level - 3)
	if a.Level == 1 {
		required = -10
	}
	e := Eligibility{GapStatus: "not_applicable", Changes: []StandingChange{}, RequiresOmega: a.Level >= 4, Status: "indeterminate", Required: required, Faction: Effective(lookup(c.Factions, a.FactionID), a.Pirate, c.Skills), Corporation: Effective(lookup(c.Corporations, a.CorporationID), a.Pirate, c.Skills), Agent: Effective(lookup(c.Agents, a.ID), a.Pirate, c.Skills)}
	sources := []struct {
		name     string
		standing Standing
	}{{"faction", e.Faction}, {"corporation", e.Corporation}, {"agent", e.Agent}}
	// Missing entries mean no relationship (neutral for thresholds), never an
	// invitation to apply social skills. Null raw/effective preserves that distinction.
	e.Best = math.Inf(-1)
	bestPossible := math.Inf(-1)
	for _, s := range sources {
		if s.standing.Minimum > e.Best {
			e.Best = s.standing.Minimum
			e.BestSource = s.name
		}
		bestPossible = math.Max(bestPossible, s.standing.Maximum)
	}
	e.BestMaximum = bestPossible
	finish := func(available bool, reason string) Eligibility {
		if available && a.Level >= 4 && c.CloneState != "omega" {
			if c.CloneState == "alpha" {
				available = false
				reason = "Level 4 and 5 missions require Omega clone state"
			} else {
				e.Status = "indeterminate"
				e.Reason = "Standings qualify, but Level 4 and 5 missions require Omega; ESI does not expose clone state. Supply --clone-state omega only if applicable"
				return e
			}
		}

		e.Available = &available
		e.Status = "unavailable"
		if available {
			e.Status = "available"
		}
		e.Reason = reason
		return e
	}
	if a.DeletedCorporation {
		return finish(false, "Agent corporation is marked deleted in the SDE")
	}
	if !a.Regular() {
		e.Reason = "Special agent (" + a.Type + "): invitations, progress, enrollment, research skills, or other requirements are not exposed by ordinary standings; check in game"
		return e
	}
	if a.Level < 1 || a.Level > 5 {
		e.Reason = "Unsupported agent level"
		return e
	}
	if a.CorporationID <= 0 || a.Corporation == "" || a.SystemID <= 0 || a.System == "" || a.LocationID <= 0 || a.Location == "" || a.Division == "" {
		e.Reason = "SDE affiliation or location metadata is incomplete"
		return e
	}
	if a.Level == 1 {
		e.GapStatus = "exact"
		zero := 0.
		e.GapMinimum = &zero
		return finish(true, "Ordinary Level 1 agents have no standings requirement")
	}
	if a.FactionID > 0 && a.Faction != "" {
		e.analyzeGap()
	}
	for _, s := range sources {
		if s.standing.Maximum <= -2 {
			return finish(false, "Disqualified by effective "+s.name+" standing at or below -2")
		}
	}
	uncertainBlock := false
	for _, s := range sources {
		if s.standing.Minimum <= -2 {
			uncertainBlock = true
		}
	}
	if a.FactionID <= 0 || a.Faction == "" {
		e.Reason = "Faction affiliation is missing; cannot rule out a faction-standing block"
		return e
	}
	if !uncertainBlock && e.Best >= required {
		return finish(true, "Effective "+e.BestSource+" standing meets the level requirement; no applicable standing is at or below -2")
	}
	if uncertainBlock || bestPossible >= required {
		e.Reason = "Eligibility depends on an unverified faction modifier or recorded-zero skill behavior; verify effective standings in game"
		return e
	}
	return finish(false, "Standing requirement not met; see the minimum effective-standing improvement plan and its source")
}
