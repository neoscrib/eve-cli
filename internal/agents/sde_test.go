package agents

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func Fixture(t *testing.T) []byte {
	t.Helper()
	files := map[string]string{
		"_sde":                    `{"_key":"sde","buildNumber":123,"releaseDate":"2026-10-27T11:00:00Z"}`,
		"agentTypes":              `{"_key":2,"name":"BasicAgent"}`,
		"npcCorporationDivisions": `{"_key":24,"name":{"en":"Security"},"internalName":"Security"}`,
		"npcCorporations":         `{"_key":20,"name":{"en":"Synthetic Corp"},"factionID":10}`,
		"factions":                `{"_key":10,"name":{"en":"Caldari State"}}`,
		"mapSolarSystems":         `{"_key":40,"name":{"en":"Synthetic System"},"securityStatus":0.8}`,
		"npcStations":             `{"_key":50,"solarSystemID":40,"celestialIndex":4,"orbitIndex":2,"ownerID":20,"operationID":1,"useOperationName":true}`,
		"stationOperations":       `{"_key":1,"operationName":{"en":"Assembly Plant"}}`,
		"agentsInSpace":           "", "epicArcs": "", "mapStargates": "",
		"types":         "{\"_key\":3359,\"name\":{\"en\":\"Connections\"}}\n{\"_key\":3357,\"name\":{\"en\":\"Diplomacy\"}}\n{\"_key\":3361,\"name\":{\"en\":\"Criminal Connections\"}}",
		"npcCharacters": `{"_key":30,"name":{"en":"Synthetic Agent"},"corporationID":20,"locationID":50,"agent":{"agentTypeID":2,"divisionID":24,"level":3}}`,
	}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for name, body := range files {
		f, e := z.Create(name + ".jsonl")
		if e != nil {
			t.Fatal(e)
		}
		fmt.Fprintln(f, body)
	}
	if e := z.Close(); e != nil {
		t.Fatal(e)
	}
	return buf.Bytes()
}
func fixtureIndex(t *testing.T) *Index {
	t.Helper()
	b := Fixture(t)
	z, e := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if e != nil {
		t.Fatal(e)
	}
	index, e := ParseSDE(context.Background(), z, 123)
	if e != nil {
		t.Fatal(e)
	}
	return index
}
func TestSDEParsingAndIndex(t *testing.T) {
	index := fixtureIndex(t)
	a, ok := index.Find(30)
	if !ok || a.Type != "BasicAgent" || a.SystemID != 40 || a.Location != "Synthetic System IV - Moon 2 - Synthetic Corp Assembly Plant" || a.Pirate == nil || *a.Pirate {
		t.Fatal(a)
	}
	if index.SkillIDs["Connections"] != 3359 {
		t.Fatal(index.SkillIDs)
	}
	store := Store{Directory: t.TempDir()}
	if e := store.Install(context.Background(), index); e != nil {
		t.Fatal(e)
	}
	loaded, e := store.Load()
	if e != nil || len(loaded.Agents) != 1 {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if e = store.Install(ctx, index); e == nil {
		t.Fatal("cancelled install accepted")
	}
	if _, e = store.Load(); e != nil {
		t.Fatal("old index lost", e)
	}
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestUpdaterAtomicFailureAndUnchangedBuild(t *testing.T) {
	archive := Fixture(t)
	store := Store{Directory: t.TempDir()}
	archiveCalls := 0
	bad := false
	client := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		body := []byte("{\"_key\":\"sde\",\"buildNumber\":123}\n")
		if r.URL.Path != "/static-data/tranquility/latest.jsonl" {
			archiveCalls++
			body = archive
			if bad {
				body = []byte("bad archive")
			}
		}
		return &http.Response{StatusCode: 200, ContentLength: int64(len(body)), Body: io.NopCloser(bytes.NewReader(body)), Header: http.Header{}, Request: r}, nil
	})}
	u := Updater{HTTP: client, Store: store, Now: func() time.Time { return time.Unix(1800000000, 0) }}
	index, changed, e := u.Update(context.Background(), false)
	if e != nil || !changed || index.Provenance.SHA256 == "" {
		t.Fatal(e)
	}
	if _, changed, e = u.Update(context.Background(), false); e != nil || changed || archiveCalls != 1 {
		t.Fatal(changed, e, archiveCalls)
	}
	bad = true
	if _, _, e = u.Update(context.Background(), true); e == nil {
		t.Fatal("bad download accepted")
	}
	preserved, e := store.Load()
	if e != nil || preserved.Provenance.SHA256 != index.Provenance.SHA256 {
		t.Fatal("known-good index lost", e)
	}
	if _, e = os.Stat(filepath.Join(store.Directory, ".update-lock")); !os.IsNotExist(e) {
		t.Fatal("lock leaked", e)
	}
	entries, _ := os.ReadDir(store.Directory)
	if len(entries) != 1 {
		t.Fatal("temporary files leaked", entries)
	}
}
func TestBadSDE(t *testing.T) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	f, _ := z.Create("_sde.jsonl")
	io.WriteString(f, `{"_key":"sde","buildNumber":123}`)
	z.Close()
	reader, _ := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if _, e := ParseSDE(context.Background(), reader, 123); e == nil {
		t.Fatal("missing required datasets accepted")
	}
	if _, e := ParseSDE(context.Background(), reader, 124); e == nil {
		t.Fatal("wrong build accepted")
	}
}
func TestOfficialSourceAndJSONPrecision(t *testing.T) {
	for _, raw := range []string{"http://developers.eveonline.com/static-data/file", "https://evil.example/static-data/file", "https://developers.eveonline.com@evil.example/static-data/file"} {
		if officialSDE(raw) {
			t.Fatal(raw)
		}
	}
	index := fixtureIndex(t)
	index.Agents[0].ID = 9223372036854775807
	b, e := json.Marshal(index)
	if e != nil || !bytes.Contains(b, []byte("9223372036854775807")) {
		t.Fatal(e)
	}
}

func TestFailedHTTPUpdatePreservesIndex(t *testing.T) {
	store := Store{Directory: t.TempDir()}
	index := fixtureIndex(t)
	if e := store.Install(context.Background(), index); e != nil {
		t.Fatal(e)
	}
	u := Updater{Store: store, HTTP: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		body := `{"_key":"sde","buildNumber":124}`
		status := 200
		if r.URL.Path != "/static-data/tranquility/latest.jsonl" {
			status = 503
			body = "unavailable"
		}
		return &http.Response{StatusCode: status, ContentLength: int64(len(body)), Body: io.NopCloser(bytes.NewBufferString(body)), Header: http.Header{}, Request: r}, nil
	})}}
	if _, _, e := u.Update(context.Background(), false); e == nil {
		t.Fatal("failed HTTP response accepted")
	}
	loaded, e := store.Load()
	if e != nil || loaded.Provenance.Build != 123 {
		t.Fatal("old index lost", e)
	}
}
