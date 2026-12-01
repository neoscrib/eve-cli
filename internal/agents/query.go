package agents

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/neoscrib/eve-cli/internal/esi"
)

type Query struct {
	Near                                               string
	MaxJumps                                           *int
	Level                                              int
	Division, Corporation, Faction, System, Sort       string
	IncludeUnavailable                                 bool
	SecurityMin, SecurityMax, StandingMin, StandingMax *float64
	Limit, Offset                                      int
}

func ParseQuery(args []string, recommend bool) (Query, error) {
	q := Query{Limit: 50, Sort: "name"}
	if recommend {
		q.Limit = 10
		q.Sort = "recommend"
	}
	pairs, e := esi.Parse(args)
	if e != nil {
		return q, e
	}
	seen := map[string]bool{}
	for _, p := range pairs {
		if seen[p.Key] {
			return q, fmt.Errorf("filter %s cannot be repeated", p.Key)
		}
		seen[p.Key] = true
		switch p.Key {
		case "level":
			n, e := strconv.Atoi(p.Value)
			if e != nil || n < 1 || n > 5 {
				return q, fmt.Errorf("level must be 1-5")
			}
			q.Level = n
		case "division":
			q.Division = p.Value
		case "corporation":
			q.Corporation = p.Value
		case "faction":
			q.Faction = p.Value
		case "system":
			q.System = p.Value
		case "available":
			v, e := strconv.ParseBool(p.Value)
			if e != nil {
				return q, fmt.Errorf("available must be true or false (false includes inaccessible and indeterminate agents)")
			}
			q.IncludeUnavailable = !v
		case "near":
			if p.Value == "" {
				return q, fmt.Errorf("near must be a system name/ID, current, or none")
			}
			q.Near = p.Value
		case "jumps":
			n, e := strconv.Atoi(p.Value)
			if e != nil || n < 0 || n > 1000 {
				return q, fmt.Errorf("jumps must be 0-1000")
			}
			q.MaxJumps = &n
		case "sort":
			switch p.Value {
			case "name", "level", "-level", "standing", "-standing", "security", "-security", "recommend", "standing-gap", "jumps":
				q.Sort = p.Value
			default:
				return q, fmt.Errorf("sort must be name, level, -level, standing, -standing, security, -security, recommend, standing-gap, or jumps")
			}
		case "limit", "offset":
			n, e := strconv.Atoi(p.Value)
			if e != nil || n < 0 || (p.Key == "limit" && (n < 1 || n > 10000)) || n > 100000 {
				return q, fmt.Errorf("limit must be 1-10000 and offset 0-100000")
			}
			if p.Key == "limit" {
				q.Limit = n
			} else {
				q.Offset = n
			}
		case "security_min", "security_max", "standing_min", "standing_max":
			v, e := strconv.ParseFloat(p.Value, 64)
			bound := 10.
			if strings.HasPrefix(p.Key, "security_") {
				bound = 1
			}
			if e != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < -bound || v > bound {
				return q, fmt.Errorf("%s must be within [%g,%g]", p.Key, -bound, bound)
			}
			switch p.Key {
			case "security_min":
				q.SecurityMin = &v
			case "security_max":
				q.SecurityMax = &v
			case "standing_min":
				q.StandingMin = &v
			case "standing_max":
				q.StandingMax = &v
			}
		default:
			return q, fmt.Errorf("unknown agent filter %q; use eve agents --help", p.Key)
		}
	}
	if q.SecurityMin != nil && q.SecurityMax != nil && *q.SecurityMin > *q.SecurityMax {
		return q, fmt.Errorf("security_min exceeds security_max")
	}
	if q.StandingMin != nil && q.StandingMax != nil && *q.StandingMin > *q.StandingMax {
		return q, fmt.Errorf("standing_min exceeds standing_max")
	}
	if q.Near == "none" && (q.MaxJumps != nil || q.Sort == "jumps") {
		return q, fmt.Errorf("jumps requires an origin; near=none disables proximity")
	}
	return q, nil
}

type Result struct {
	Jumps                    *int         `json:"jumps"`
	RouteStatus              string       `json:"route_status"`
	Progression              *Progression `json:"progression,omitempty"`
	Agent                    Agent        `json:"agent"`
	Eligibility              Eligibility  `json:"eligibility"`
	PersonalStandingRecorded bool         `json:"personal_standing_recorded"`
	Recommendation           string       `json:"recommendation,omitempty"`
}

func matches(filter, name string, id int64) bool {
	return filter == "" || strings.EqualFold(filter, name) || filter == strconv.FormatInt(id, 10)
}
func divisionName(s string) string {
	if strings.EqualFold(s, "R&D") {
		return "research"
	}
	return strings.ToLower(s)
}
func (q Query) Match(r Result) bool {
	a, e := r.Agent, r.Eligibility
	if !q.spatialMatch(r) {
		return false
	}
	if !q.IncludeUnavailable && (e.Available == nil || !*e.Available) {
		return false
	}
	if q.Level != 0 && q.Level != a.Level {
		return false
	}
	if q.Division != "" && divisionName(q.Division) != divisionName(a.Division) {
		return false
	}
	if !matches(q.Corporation, a.Corporation, a.CorporationID) || !matches(q.Faction, a.Faction, a.FactionID) || !matches(q.System, a.System, a.SystemID) {
		return false
	}
	if q.SecurityMin != nil && (a.Security == nil || *a.Security < *q.SecurityMin) {
		return false
	}
	if q.SecurityMax != nil && (a.Security == nil || *a.Security > *q.SecurityMax) {
		return false
	}
	return (q.StandingMin == nil || e.Best >= *q.StandingMin) && (q.StandingMax == nil || e.Best <= *q.StandingMax)
}
func security(a Agent) float64 {
	if a.Security == nil {
		return -math.MaxFloat64
	}
	return *a.Security
}
func (q Query) Select(results []Result) ([]Result, int) {
	filtered := []Result{}
	for _, r := range results {
		if q.Match(r) {
			filtered = append(filtered, r)
		}
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		a, b := filtered[i], filtered[j]
		switch q.Sort {

		case "standing-gap":
			ra, rb := standingGapRank(a), standingGapRank(b)
			if ra != rb {
				return ra < rb
			}
			if ra <= 1 {
				if a.Eligibility.Gap != b.Eligibility.Gap {
					return a.Eligibility.Gap < b.Eligibility.Gap
				}
				if a.Eligibility.GapExclusive != b.Eligibility.GapExclusive {
					return !a.Eligibility.GapExclusive
				}
			}
			if distance(a) != distance(b) {
				return distance(a) < distance(b)
			}
		case "jumps":
			if distance(a) != distance(b) {
				return distance(a) < distance(b)
			}
		case "recommend":
			if availabilityRank(a) != availabilityRank(b) {
				return availabilityRank(a) < availabilityRank(b)
			}
			if a.Agent.Level != b.Agent.Level {
				return a.Agent.Level > b.Agent.Level
			}
			if distance(a) != distance(b) {
				return distance(a) < distance(b)
			}
			if (usefulCorpStanding(a) > 0) != (usefulCorpStanding(b) > 0) {
				return usefulCorpStanding(a) > 0
			}
			if progressionGap(a) != progressionGap(b) {
				return progressionGap(a) < progressionGap(b)
			}
			if usefulCorpStanding(a) != usefulCorpStanding(b) {
				return usefulCorpStanding(a) > usefulCorpStanding(b)
			}
			ca, sa := securityPreference(a.Agent)
			cb, sb := securityPreference(b.Agent)
			if ca != cb {
				return ca < cb
			}
			if sa != sb {
				return sa < sb
			}
			if a.Eligibility.Best != b.Eligibility.Best {
				return a.Eligibility.Best > b.Eligibility.Best
			}
		case "level", "-level":
			if a.Agent.Level != b.Agent.Level {
				if q.Sort == "level" {
					return a.Agent.Level < b.Agent.Level
				}
				return a.Agent.Level > b.Agent.Level
			}
		case "standing", "-standing":
			if a.Eligibility.Best != b.Eligibility.Best {
				if q.Sort == "standing" {
					return a.Eligibility.Best < b.Eligibility.Best
				}
				return a.Eligibility.Best > b.Eligibility.Best
			}
		case "security", "-security":
			if security(a.Agent) != security(b.Agent) {
				if q.Sort == "security" {
					return security(a.Agent) < security(b.Agent)
				}
				return security(a.Agent) > security(b.Agent)
			}
		}
		if a.Agent.Name != b.Agent.Name {
			return a.Agent.Name < b.Agent.Name
		}
		return a.Agent.ID < b.Agent.ID
	})
	total := len(filtered)
	if q.Offset >= total {
		return []Result{}, total
	}
	end := q.Offset + q.Limit
	if end > total {
		end = total
	}
	return filtered[q.Offset:end], total
}
