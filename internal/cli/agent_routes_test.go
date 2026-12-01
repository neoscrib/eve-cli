package cli

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/neoscrib/eve-cli/internal/agents"

	"github.com/neoscrib/eve-cli/internal/esi"
	"github.com/neoscrib/eve-cli/internal/spec"
	"golang.org/x/oauth2"
)

func routingFixture(t *testing.T, locationScope bool) (dependencies, *int, *int) {
	t.Helper()
	d, calls := agentFixture(t)
	store, _ := agentStore()
	index, e := store.Load()
	if e != nil {
		t.Fatal(e)
	}
	index.Systems = []agents.System{{ID: 40, Name: "Nein", Neighbors: []int64{41}}, {ID: 41, Name: "Middle", Neighbors: []int64{40, 42}}, {ID: 42, Name: "Lustrevik", Neighbors: []int64{41}}, {ID: 43, Name: "Disconnected"}}
	for i := range index.Agents {
		switch index.Agents[i].ID {
		case 30:
			index.Agents[i].SystemID = 42
			index.Agents[i].System = "Lustrevik"
		case 33:
			index.Agents[i].SystemID = 43
			index.Agents[i].System = "Disconnected"
		default:
			index.Agents[i].System = "Nein"
		}
	}
	if e = store.Install(context.Background(), index); e != nil {
		t.Fatal(e)
	}
	if locationScope {
		m, err := d.manager("", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		profile, err := m.Selected(context.Background(), "")
		if err != nil {
			t.Fatal(err)
		}
		registry, _ := spec.Bundled()
		op, _, _ := registry.Find("/characters/{character_id}/location", "GET")
		for _, requirement := range op.Security {
			profile.Scopes = append(profile.Scopes, requirement["OAuth2"]...)
		}
		expiry := time.Now().Add(time.Hour)
		profile.Expires = expiry
		if err = m.SaveLogin(context.Background(), profile.Identity, "synthetic-client", &oauth2.Token{AccessToken: "synthetic-agent-test-access", TokenType: "Bearer", Expiry: expiry}); err != nil {
			t.Fatal(err)
		}
	}
	locationCalls := 0
	original := d.client
	d.client = func(timeout time.Duration) *esi.Client {
		client := original(timeout)
		inner := client.HTTP.Transport
		client.HTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/characters/12345678/location" {
				locationCalls++
				if r.Header.Get("Authorization") == "" {
					t.Fatal("location fetched without selected profile")
				}
				return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"solar_system_id":40}`)), Request: r}, nil
			}
			return inner.RoundTrip(r)
		})
		return client
	}
	return d, calls, &locationCalls
}
func TestExplicitNearFiltersByRealGateDistancesWithoutLocationRequest(t *testing.T) {
	d, calls, locations := routingFixture(t, true)
	out, _, e := runAgentCommand(t, d, "agents", "level=3", "near=Nein", "jumps=10")
	if e != nil {
		t.Fatal(e)
	}
	var report agentReport
	if e = json.Unmarshal([]byte(out), &report); e != nil {
		t.Fatal(e)
	}
	if report.Total != 1 || report.Proximity.Origin.Name != "Nein" || report.Results[0].Jumps == nil || *report.Results[0].Jumps != 2 || *calls != 2 || *locations != 0 {
		t.Fatal(out, *calls, *locations)
	}
	out, _, e = runAgentCommand(t, d, "agents", "level=3", "near=Nein", "jumps=1")
	if e != nil {
		t.Fatal(e)
	}
	json.Unmarshal([]byte(out), &report)
	if report.Total != 0 {
		t.Fatal(out)
	}
}
func TestDefaultOriginUsesLocationOnlyWithExistingScope(t *testing.T) {
	d, calls, locations := routingFixture(t, true)
	out, _, e := runAgentCommand(t, d, "agents", "recommend", "division=security")
	if e != nil {
		t.Fatal(e)
	}
	var report agentReport
	json.Unmarshal([]byte(out), &report)
	if report.Proximity.Origin == nil || report.Proximity.Origin.Source != "character_location" || *locations != 1 || *calls != 2 {
		t.Fatal(out, *locations, *calls)
	}
	out, _, e = runAgentCommand(t, d, "agents", "near=none")
	if e != nil {
		t.Fatal(e)
	}
	json.Unmarshal([]byte(out), &report)
	if report.Proximity.Status != "disabled" || *locations != 1 {
		t.Fatal(out, *locations)
	}
}
func TestMissingLocationScopeFallsBackButExplicitRadiusFails(t *testing.T) {
	d, calls, locations := routingFixture(t, false)
	out, diagnostics, e := runAgentCommand(t, d, "agents", "recommend")
	if e != nil || !strings.Contains(diagnostics, "Proximity unavailable") {
		t.Fatal(out, diagnostics, e)
	}
	var report agentReport
	json.Unmarshal([]byte(out), &report)
	if report.Proximity.Origin != nil || *locations != 0 || *calls != 2 {
		t.Fatal(out, *locations, *calls)
	}
	out, _, e = runAgentCommand(t, d, "agents", "jumps=10")
	if ExitCode(e) != 4 || out != "" || *calls != 2 {
		t.Fatal(out, e, *calls)
	}
	out, _, e = runAgentCommand(t, d, "agents", "near=NotASystem", "jumps=10")
	if e == nil || *calls != 2 {
		t.Fatal(out, e, *calls)
	}
}
func TestUnavailableGapAndProgressionOutput(t *testing.T) {
	d, _, _ := routingFixture(t, false)
	original := d.client
	d.client = func(timeout time.Duration) *esi.Client {
		client := original(timeout)
		inner := client.HTTP.Transport
		client.HTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if strings.HasSuffix(r.URL.Path, "/standings") {
				return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`[{"from_id":20,"from_type":"npc_corp","standing":1}]`)), Request: r}, nil
			}
			if strings.HasSuffix(r.URL.Path, "/skills") {
				return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"skills":[]}`)), Request: r}, nil
			}
			return inner.RoundTrip(r)
		})
		return client
	}
	out, _, e := runAgentCommand(t, d, "agents", "level=3", "available=false", "sort=standing-gap", "limit=20", "near=Nein", "jumps=10", "--output", "md")
	if e != nil || !strings.Contains(out, "Gap") || !strings.Contains(out, "Source") || !strings.Contains(out, "Corp missions") {
		t.Fatal(out, e)
	}
	out, _, e = runAgentCommand(t, d, "agents", "progression", "near=Nein", "jumps=10", "--clone-state", "omega")
	if e != nil {
		t.Fatal(e)
	}
	var report agentReport
	if e = json.Unmarshal([]byte(out), &report); e != nil {
		t.Fatal(e)
	}
	if report.Total != 1 || report.Results[0].Agent.ID != 30 || report.Results[0].Eligibility.Gap != 2 || report.Results[0].Eligibility.GapSource != "corporation" || len(report.Results[0].Progression.TrainingAgents) != 1 {
		t.Fatal(out)
	}
	out, _, e = runAgentCommand(t, d, "agents", "show", "30", "--output", "md")
	if e != nil || !strings.Contains(out, "Standing gap source") || !strings.Contains(out, "Accessible corporation agent") {
		t.Fatal(out, e)
	}
}
func TestOptionalLocationFailureDoesNotSpoilPrimaryResults(t *testing.T) {
	d, _, _ := routingFixture(t, true)
	original := d.client
	d.client = func(timeout time.Duration) *esi.Client {
		c := original(timeout)
		inner := c.HTTP.Transport
		c.HTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if strings.HasSuffix(r.URL.Path, "/location") {
				return &http.Response{StatusCode: 403, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{}`)), Request: r}, nil
			}
			return inner.RoundTrip(r)
		})
		return c
	}
	out, _, e := runAgentCommand(t, d, "agents", "recommend")
	if e != nil {
		t.Fatal(e)
	}
	var report agentReport
	json.Unmarshal([]byte(out), &report)
	if report.Proximity.Status != "request_failed" || report.Proximity.Origin != nil {
		t.Fatal(out)
	}
	out, _, e = runAgentCommand(t, d, "agents", "near=current", "jumps=10")
	if e == nil || out != "" {
		t.Fatal(out, e)
	}
}
func TestOldIndexGivesActionableMigrationError(t *testing.T) {
	index := agents.Index{Provenance: agents.Provenance{FormatVersion: 1}}
	if e := index.Validate(); e == nil || !strings.Contains(e.Error(), "agents update") {
		t.Fatal(e)
	}
}
