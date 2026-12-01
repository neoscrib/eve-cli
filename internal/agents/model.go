// Package agents joins the official SDE directory with verified character data.
package agents

import (
	"fmt"
	"sort"
	"time"
)

const IndexVersion = 2
const RulesVersion = "2026-10-28.2"

type Agent struct {
	ID                 int64    `json:"agent_id"`
	Name               string   `json:"agent_name"`
	Level              int      `json:"level"`
	DivisionID         int64    `json:"division_id"`
	Division           string   `json:"division"`
	Type               string   `json:"agent_type"`
	CorporationID      int64    `json:"corporation_id"`
	Corporation        string   `json:"corporation_name"`
	FactionID          int64    `json:"faction_id"`
	Faction            string   `json:"faction_name"`
	SystemID           int64    `json:"solar_system_id"`
	System             string   `json:"solar_system_name"`
	LocationID         int64    `json:"location_id"`
	Location           string   `json:"location_name"`
	Security           *float64 `json:"security_status"`
	Pirate             *bool    `json:"pirate"`
	DeletedCorporation bool     `json:"deleted_corporation,omitempty"`
	InSpace            bool     `json:"in_space,omitempty"`
	EpicArc            bool     `json:"epic_arc,omitempty"`
	ResearchSkills     []int64  `json:"research_skill_ids,omitempty"`
}

func (a Agent) Regular() bool {
	return a.Type == "BasicAgent" && !a.InSpace && !a.EpicArc && a.Division != "R&D" && a.Division != "Research"
}

type Provenance struct {
	FormatVersion int       `json:"format_version"`
	Build         int64     `json:"sde_build"`
	ReleasedAt    time.Time `json:"sde_release_date"`
	UpdatedAt     time.Time `json:"updated_at"`
	Source        string    `json:"source"`
	SHA256        string    `json:"archive_sha256"`
	Rules         string    `json:"rules_version"`
}
type Index struct {
	Systems    []System         `json:"solar_systems"`
	Provenance Provenance       `json:"source_data"`
	SkillIDs   map[string]int64 `json:"skill_ids"`
	Agents     []Agent          `json:"agents"`
}

func (i *Index) Validate() error {
	if i.Provenance.FormatVersion != IndexVersion {
		return fmt.Errorf("agent index format is outdated; run eve agents update")
	}
	if i.Provenance.Build <= 0 || len(i.Agents) == 0 {
		return fmt.Errorf("invalid agent index version, build, or empty directory")
	}
	normalizeSystems(i.Systems)
	if _, e := NewGraph(i.Systems); e != nil {
		return e
	}
	for _, name := range []string{"Connections", "Diplomacy", "Criminal Connections"} {
		if i.SkillIDs[name] <= 0 {
			return fmt.Errorf("SDE missing %s skill", name)
		}
	}
	sort.Slice(i.Agents, func(a, b int) bool { return i.Agents[a].ID < i.Agents[b].ID })
	for n, a := range i.Agents {
		if a.ID <= 0 || a.Name == "" || (n > 0 && i.Agents[n-1].ID == a.ID) {
			return fmt.Errorf("invalid or duplicate agent record")
		}
	}
	return nil
}
func (i *Index) Find(id int64) (Agent, bool) {
	n := sort.Search(len(i.Agents), func(n int) bool { return i.Agents[n].ID >= id })
	if n < len(i.Agents) && i.Agents[n].ID == id {
		return i.Agents[n], true
	}
	return Agent{}, false
}

// This is a reviewed mechanics classification, not an agent directory. The SDE
// does not export CONCORD's faction relationships. Unreviewed factions remain
// unknown; evaluation uses bounds instead of assuming Connections applies.
func pirateFaction(name string) *bool {
	var v bool
	switch name {
	case "Guristas Pirates", "Angel Cartel", "Blood Raider Covenant", "Sansha's Nation", "Serpentis":
		v = true
	case "Caldari State", "Minmatar Republic", "Amarr Empire", "Gallente Federation", "Ammatar Mandate", "Khanid Kingdom":
		v = false
	default:
		return nil
	}
	return &v
}
