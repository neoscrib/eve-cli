package agents

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

type localized map[string]string

func (l localized) English() string { return l["en"] }

type record struct {
	ID            int64     `json:"_key"`
	Name          localized `json:"name"`
	CorporationID int64     `json:"corporationID"`
	FactionID     int64     `json:"factionID"`
	LocationID    int64     `json:"locationID"`
	SystemID      int64     `json:"solarSystemID"`
	Security      *float64  `json:"securityStatus"`
	Deleted       bool      `json:"deleted"`
	Agent         *struct {
		TypeID     int64 `json:"agentTypeID"`
		DivisionID int64 `json:"divisionID"`
		Level      int   `json:"level"`
	} `json:"agent"`
	Skills []struct {
		TypeID int64 `json:"typeID"`
	} `json:"skills"`
	CelestialIndex   int       `json:"celestialIndex"`
	OrbitIndex       int       `json:"orbitIndex"`
	OwnerID          int64     `json:"ownerID"`
	OperationID      int64     `json:"operationID"`
	UseOperationName bool      `json:"useOperationName"`
	OperationName    localized `json:"operationName"`
}

func scanFile(ctx context.Context, z *zip.Reader, name string, visit func([]byte) error) error {
	var found *zip.File
	for _, f := range z.File {
		if f.Name == name+".jsonl" {
			if found != nil {
				return fmt.Errorf("duplicate SDE file %s", name)
			}
			found = f
		}
	}
	if found == nil {
		return fmt.Errorf("SDE missing %s.jsonl", name)
	}
	if found.UncompressedSize64 > 256<<20 {
		return fmt.Errorf("SDE %s exceeds 256 MiB safety limit", name)
	}
	f, e := found.Open()
	if e != nil {
		return e
	}
	defer f.Close()
	scanner := bufio.NewScanner(io.LimitReader(f, 256<<20+1))
	scanner.Buffer(make([]byte, 64<<10), 4<<20)
	line := 0
	for scanner.Scan() {
		line++
		if e := ctx.Err(); e != nil {
			return e
		}
		if len(strings.TrimSpace(string(scanner.Bytes()))) == 0 {
			continue
		}
		if e := visit(scanner.Bytes()); e != nil {
			return fmt.Errorf("SDE %s line %d: %w", name, line, e)
		}
	}
	return scanner.Err()
}
func ParseSDE(ctx context.Context, z *zip.Reader, expectedBuild int64) (*Index, error) {
	index := &Index{Provenance: Provenance{FormatVersion: IndexVersion, Rules: RulesVersion}, SkillIDs: map[string]int64{}}
	if e := scanFile(ctx, z, "_sde", func(b []byte) error {
		var m struct {
			Key   string    `json:"_key"`
			Build int64     `json:"buildNumber"`
			Date  time.Time `json:"releaseDate"`
		}
		if e := json.Unmarshal(b, &m); e != nil {
			return e
		}
		if m.Key == "sde" {
			index.Provenance.Build = m.Build
			index.Provenance.ReleasedAt = m.Date
		}
		return nil
	}); e != nil {
		return nil, e
	}
	if index.Provenance.Build != expectedBuild {
		return nil, fmt.Errorf("SDE archive build does not match manifest")
	}
	maps := map[string]map[int64]record{}
	for _, name := range []string{"npcCorporations", "factions", "mapSolarSystems", "npcStations", "stationOperations"} {
		rows := map[int64]record{}
		if e := scanFile(ctx, z, name, func(b []byte) error {
			var r record
			if e := json.Unmarshal(b, &r); e != nil {
				return e
			}
			if r.ID <= 0 {
				return fmt.Errorf("missing _key")
			}
			if _, ok := rows[r.ID]; ok {
				return fmt.Errorf("duplicate _key")
			}
			rows[r.ID] = r
			return nil
		}); e != nil {
			return nil, e
		}
		if len(rows) == 0 {
			return nil, fmt.Errorf("empty SDE %s", name)
		}
		maps[name] = rows
	}

	neighbors := map[int64][]int64{}
	if e := scanFile(ctx, z, "mapStargates", func(b []byte) error {
		var gate struct {
			SystemID    int64 `json:"solarSystemID"`
			Destination struct {
				SystemID int64 `json:"solarSystemID"`
			} `json:"destination"`
		}
		if e := json.Unmarshal(b, &gate); e != nil {
			return e
		}
		if _, ok := maps["mapSolarSystems"][gate.SystemID]; !ok {
			return fmt.Errorf("stargate source system missing")
		}
		if _, ok := maps["mapSolarSystems"][gate.Destination.SystemID]; !ok {
			return fmt.Errorf("stargate destination system missing")
		}
		neighbors[gate.SystemID] = append(neighbors[gate.SystemID], gate.Destination.SystemID)
		return nil
	}); e != nil {
		return nil, e
	}
	for id, system := range maps["mapSolarSystems"] {
		index.Systems = append(index.Systems, System{ID: id, Name: system.Name.English(), Security: system.Security, Neighbors: neighbors[id]})
	}
	types := map[int64]string{}
	if e := scanFile(ctx, z, "agentTypes", func(b []byte) error {
		var r struct {
			ID   int64  `json:"_key"`
			Name string `json:"name"`
		}
		if e := json.Unmarshal(b, &r); e != nil {
			return e
		}
		types[r.ID] = r.Name
		return nil
	}); e != nil {
		return nil, e
	}
	if len(types) == 0 {
		return nil, fmt.Errorf("empty agentTypes")
	}
	divisions := map[int64]string{}
	if e := scanFile(ctx, z, "npcCorporationDivisions", func(b []byte) error {
		var r struct {
			ID       int64     `json:"_key"`
			Name     localized `json:"name"`
			Internal string    `json:"internalName"`
		}
		if e := json.Unmarshal(b, &r); e != nil {
			return e
		}
		divisions[r.ID] = r.Name.English()
		return nil
	}); e != nil {
		return nil, e
	}
	if len(divisions) == 0 {
		return nil, fmt.Errorf("empty divisions")
	}
	inSpace := map[int64]int64{}
	if e := scanFile(ctx, z, "agentsInSpace", func(b []byte) error {
		var r record
		if e := json.Unmarshal(b, &r); e != nil {
			return e
		}
		inSpace[r.ID] = r.SystemID
		return nil
	}); e != nil {
		return nil, e
	}
	epic := map[int64]bool{}
	if e := scanFile(ctx, z, "epicArcs", func(b []byte) error {
		var r struct {
			Missions []struct {
				ID int64 `json:"agentID"`
			} `json:"missions"`
		}
		if e := json.Unmarshal(b, &r); e != nil {
			return e
		}
		for _, m := range r.Missions {
			epic[m.ID] = true
		}
		return nil
	}); e != nil {
		return nil, e
	}
	if e := scanFile(ctx, z, "types", func(b []byte) error {
		var r record
		if e := json.Unmarshal(b, &r); e != nil {
			return e
		}
		switch r.Name.English() {
		case "Connections", "Criminal Connections", "Diplomacy":
			index.SkillIDs[r.Name.English()] = r.ID
		}
		return nil
	}); e != nil {
		return nil, e
	}
	if e := scanFile(ctx, z, "npcCharacters", func(b []byte) error {
		var r record
		if e := json.Unmarshal(b, &r); e != nil {
			return e
		}
		if r.Agent == nil {
			return nil
		}
		corp := maps["npcCorporations"][r.CorporationID]
		faction := maps["factions"][corp.FactionID]
		station, stationFound := maps["npcStations"][r.LocationID]
		systemID, space := inSpace[r.ID]
		if stationFound {
			systemID = station.SystemID
		}
		system := maps["mapSolarSystems"][systemID]
		a := Agent{ID: r.ID, Name: r.Name.English(), Level: r.Agent.Level, DivisionID: r.Agent.DivisionID, Division: divisions[r.Agent.DivisionID], Type: types[r.Agent.TypeID], CorporationID: r.CorporationID, Corporation: corp.Name.English(), FactionID: corp.FactionID, Faction: faction.Name.English(), SystemID: systemID, System: system.Name.English(), LocationID: r.LocationID, Security: system.Security, Pirate: pirateFaction(faction.Name.English()), DeletedCorporation: corp.Deleted, InSpace: space, EpicArc: epic[r.ID]}
		if stationFound {
			a.Location = station.Name.English()
			if a.Location == "" && a.System != "" {
				orbit := a.System
				if station.CelestialIndex > 0 {
					orbit += " " + roman(station.CelestialIndex)
				}
				if station.OrbitIndex > 0 {
					orbit += " - Moon " + strconv.Itoa(station.OrbitIndex)
				}
				owner := maps["npcCorporations"][station.OwnerID].Name.English()
				if owner != "" {
					a.Location = orbit + " - " + owner
					if station.UseOperationName {
						operation := maps["stationOperations"][station.OperationID].OperationName.English()
						if operation != "" {
							a.Location += " " + operation
						}
					}
				}
			}
		}
		for _, skill := range r.Skills {
			if a.Type != "ResearchAgent" {
				break
			}
			a.ResearchSkills = append(a.ResearchSkills, skill.TypeID)
		}
		index.Agents = append(index.Agents, a)
		return nil
	}); e != nil {
		return nil, e
	}
	ordinary, complete := 0, 0
	for _, a := range index.Agents {
		if a.Regular() {
			ordinary++
			if a.Corporation != "" && a.System != "" && a.Location != "" && a.Division != "" {
				complete++
			}
		}
	}
	if ordinary == 0 || complete == 0 {
		return nil, fmt.Errorf("SDE has no ordinary agents with usable affiliation and location metadata")
	}
	if e := index.Validate(); e != nil {
		return nil, e
	}
	return index, nil
}
func roman(n int) string {
	if n < 1 || n > 3999 {
		return strconv.Itoa(n)
	}
	var b strings.Builder
	for _, r := range []struct {
		n int
		s string
	}{{1000, "M"}, {900, "CM"}, {500, "D"}, {400, "CD"}, {100, "C"}, {90, "XC"}, {50, "L"}, {40, "XL"}, {10, "X"}, {9, "IX"}, {5, "V"}, {4, "IV"}, {1, "I"}} {
		for n >= r.n {
			b.WriteString(r.s)
			n -= r.n
		}
	}
	return b.String()
}
