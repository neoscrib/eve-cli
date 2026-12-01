package agents

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// Opt-in public artifact conformance test. No network or character credentials.
func TestOfficialSDEOptIn(t *testing.T) {
	path := os.Getenv("EVE_TEST_SDE_ARCHIVE")
	if path == "" {
		t.Skip("set EVE_TEST_SDE_ARCHIVE and EVE_TEST_SDE_BUILD to validate a downloaded official archive")
	}
	build, e := strconv.ParseInt(os.Getenv("EVE_TEST_SDE_BUILD"), 10, 64)
	if e != nil {
		t.Fatal(e)
	}
	z, e := zip.OpenReader(path)
	if e != nil {
		t.Fatal(e)
	}
	defer z.Close()
	index, e := ParseSDE(context.Background(), &z.Reader, build)
	if e != nil {
		t.Fatal(e)
	}
	regular, missing := 0, 0
	for _, a := range index.Agents {
		if a.Regular() {
			regular++
			if a.Location == "" || a.System == "" || a.Faction == "" {
				missing++
			}
		}
	}
	t.Logf("build=%d agents=%d ordinary=%d ordinary_with_missing_metadata=%d", build, len(index.Agents), regular, missing)
	graph, e := NewGraph(index.Systems)
	if e != nil {
		t.Fatal(e)
	}
	links := 0
	for _, system := range index.Systems {
		links += len(system.Neighbors)
	}
	t.Logf("systems=%d directed_stargate_links=%d", len(index.Systems), links)
	origin, e := graph.Resolve("Nein")
	if e != nil {
		t.Fatal(e)
	}
	destination, e := graph.Resolve("Lustrevik")
	if e != nil {
		t.Fatal(e)
	}
	distances, e := graph.Distances(context.Background(), origin.ID)
	if e != nil {
		t.Fatal(e)
	}
	jumps, ok := distances[destination.ID]
	if !ok {
		t.Fatal("test systems disconnected in official SDE")
	}
	t.Logf("Nein to Lustrevik: %d stargate jumps", jumps)
	store := Store{Directory: filepath.Join(t.TempDir(), "agents")}
	if e = store.Install(context.Background(), index); e != nil {
		t.Fatal(e)
	}
	if _, e = store.Load(); e != nil {
		t.Fatal(e)
	}
	info, e := os.Stat(store.Path())
	if e != nil {
		t.Fatal(e)
	}
	t.Logf("compressed_index_bytes=%d", info.Size())
	if len(index.Agents) < 1000 {
		t.Fatal("unexpectedly small real directory")
	}
}
