package agents

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// System stores topology only; no character location is persisted in this index.
type System struct {
	ID        int64    `json:"system_id"`
	Name      string   `json:"name"`
	Security  *float64 `json:"security_status"`
	Neighbors []int64  `json:"stargate_neighbors"`
}
type Graph struct {
	systems map[int64]System
	names   map[string][]int64
}

func NewGraph(systems []System) (*Graph, error) {
	if len(systems) == 0 {
		return nil, fmt.Errorf("agent index lacks stargate topology; run eve agents update")
	}
	g := &Graph{systems: map[int64]System{}, names: map[string][]int64{}}
	for _, s := range systems {
		if s.ID <= 0 || s.Name == "" {
			return nil, fmt.Errorf("invalid SDE solar system")
		}
		if _, ok := g.systems[s.ID]; ok {
			return nil, fmt.Errorf("duplicate SDE solar system")
		}
		g.systems[s.ID] = s
		g.names[strings.ToLower(s.Name)] = append(g.names[strings.ToLower(s.Name)], s.ID)
	}
	for _, s := range systems {
		for _, dest := range s.Neighbors {
			if _, ok := g.systems[dest]; !ok || dest == s.ID {
				return nil, fmt.Errorf("invalid SDE stargate link from %d to %d", s.ID, dest)
			}
		}
	}
	return g, nil
}
func (g *Graph) Resolve(selector string) (System, error) {
	if id, e := strconv.ParseInt(selector, 10, 64); e == nil {
		if s, ok := g.systems[id]; ok {
			return s, nil
		}
		return System{}, fmt.Errorf("unknown solar system ID %s; run eve agents update if needed", selector)
	}
	ids := g.names[strings.ToLower(selector)]
	if len(ids) == 0 {
		return System{}, fmt.Errorf("unknown solar system %q", selector)
	}
	if len(ids) > 1 {
		return System{}, fmt.Errorf("ambiguous solar system %q; select by ID", selector)
	}
	return g.systems[ids[0]], nil
}

// Distances traverses actual directed SDE stargate links. Unvisited systems are
// unreachable by this topology, not zero jumps or straight-line approximations.
func (g *Graph) Distances(ctx context.Context, origin int64) (map[int64]int, error) {
	if _, ok := g.systems[origin]; !ok {
		return nil, fmt.Errorf("origin is missing from the SDE graph")
	}
	distance := map[int64]int{origin: 0}
	queue := []int64{origin}
	for head := 0; head < len(queue); head++ {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		id := queue[head]
		for _, next := range g.systems[id].Neighbors {
			if _, seen := distance[next]; seen {
				continue
			}
			distance[next] = distance[id] + 1
			queue = append(queue, next)
		}
	}
	return distance, nil
}
func (g *Graph) Has(id int64) bool { _, ok := g.systems[id]; return ok }
func normalizeSystems(systems []System) {
	sort.Slice(systems, func(i, j int) bool { return systems[i].ID < systems[j].ID })
	for i := range systems {
		neighbors := systems[i].Neighbors
		sort.Slice(neighbors, func(a, b int) bool { return neighbors[a] < neighbors[b] })
		unique := neighbors[:0]
		for _, id := range neighbors {
			if len(unique) == 0 || unique[len(unique)-1] != id {
				unique = append(unique, id)
			}
		}
		systems[i].Neighbors = unique
	}
}

type Origin struct {
	SystemID int64  `json:"system_id"`
	Name     string `json:"system_name"`
	Source   string `json:"source"`
}
type Proximity struct {
	Origin   *Origin `json:"origin"`
	Status   string  `json:"status"`
	Policy   string  `json:"policy"`
	MaxJumps *int    `json:"max_jumps"`
}

func ApplyDistances(ctx context.Context, results []Result, g *Graph, origin *Origin) error {
	var distances map[int64]int
	if origin != nil {
		var e error
		distances, e = g.Distances(ctx, origin.SystemID)
		if e != nil {
			return e
		}
	}
	for i := range results {
		results[i].Jumps = nil
		results[i].RouteStatus = "origin_unknown"
		if origin == nil {
			continue
		}
		if !g.Has(results[i].Agent.SystemID) {
			results[i].RouteStatus = "destination_unknown"
			continue
		}
		if d, ok := distances[results[i].Agent.SystemID]; ok {
			value := d
			results[i].Jumps = &value
			results[i].RouteStatus = "reachable"
		} else {
			results[i].RouteStatus = "unreachable"
		}
	}
	return nil
}
