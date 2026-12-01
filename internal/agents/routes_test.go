package agents

import (
	"context"
	"testing"
)

func graphFixture(t *testing.T) *Graph {
	t.Helper()
	g, e := NewGraph([]System{{ID: 1, Name: "Origin", Neighbors: []int64{2}}, {ID: 2, Name: "Middle", Neighbors: []int64{3}}, {ID: 3, Name: "Destination"}, {ID: 4, Name: "Isolated"}})
	if e != nil {
		t.Fatal(e)
	}
	return g
}
func TestActualGateDistancesAndMissingRoutes(t *testing.T) {
	g := graphFixture(t)
	distance, e := g.Distances(context.Background(), 1)
	if e != nil || distance[1] != 0 || distance[3] != 2 {
		t.Fatal(distance, e)
	}
	if _, ok := distance[4]; ok {
		t.Fatal("disconnected system given a distance")
	}
	back, e := g.Distances(context.Background(), 3)
	if e != nil {
		t.Fatal(e)
	}
	if _, ok := back[1]; ok {
		t.Fatal("invented reverse gates")
	}
	results := []Result{{Agent: Agent{SystemID: 1}}, {Agent: Agent{SystemID: 3}}, {Agent: Agent{SystemID: 4}}, {Agent: Agent{SystemID: 999}}}
	if e = ApplyDistances(context.Background(), results, g, &Origin{SystemID: 1}); e != nil {
		t.Fatal(e)
	}
	if *results[0].Jumps != 0 || *results[1].Jumps != 2 || results[2].Jumps != nil || results[2].RouteStatus != "unreachable" || results[3].RouteStatus != "destination_unknown" {
		t.Fatal(results)
	}
	q, _ := ParseQuery([]string{"available=false", "near=Origin", "jumps=1"}, false)
	if q.Match(results[1]) || q.Match(results[2]) || !q.Match(results[0]) {
		t.Fatal("radius filter incorrect")
	}
	if e = ApplyDistances(context.Background(), results, g, nil); e != nil || results[0].Jumps != nil || results[0].RouteStatus != "origin_unknown" {
		t.Fatal(e)
	}
}
func TestSystemResolutionAndCancellation(t *testing.T) {
	g := graphFixture(t)
	s, e := g.Resolve("oRiGiN")
	if e != nil || s.ID != 1 {
		t.Fatal(s, e)
	}
	s, e = g.Resolve("3")
	if e != nil || s.Name != "Destination" {
		t.Fatal(s, e)
	}
	for _, bad := range []string{"unknown", "999"} {
		if _, e = g.Resolve(bad); e == nil {
			t.Fatal(bad)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e = g.Distances(ctx, 1); e != context.Canceled {
		t.Fatal(e)
	}
	if _, e = NewGraph([]System{{ID: 1, Name: "Broken", Neighbors: []int64{2}}}); e == nil {
		t.Fatal("broken link accepted")
	}
	g, e = NewGraph([]System{{ID: 1, Name: "Same"}, {ID: 2, Name: "Same"}})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = g.Resolve("same"); e == nil {
		t.Fatal("ambiguous name accepted")
	}
}
