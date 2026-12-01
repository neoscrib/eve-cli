package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/neoscrib/eve-cli/internal/agents"
	"github.com/neoscrib/eve-cli/internal/auth"
	"github.com/neoscrib/eve-cli/internal/esi"
	"github.com/neoscrib/eve-cli/internal/spec"
	"golang.org/x/oauth2"
)

func agentFixture(t *testing.T) (dependencies, *int) {
	t.Helper()
	m, d := setupProfiles(t)
	index := &agents.Index{Provenance: agents.Provenance{FormatVersion: agents.IndexVersion, Build: 123, Rules: agents.RulesVersion}, SkillIDs: map[string]int64{"Connections": 3359, "Diplomacy": 3357, "Criminal Connections": 3361}, Agents: []agents.Agent{}, Systems: []agents.System{{ID: 40, Name: "Synthetic System"}}}
	security := .8
	pirate := false
	for _, a := range []struct {
		id    int64
		name  string
		level int
		kind  string
	}{{30, "Synthetic Agent", 3, "BasicAgent"}, {31, "Synthetic Storyline Agent", 1, "StorylineMissionAgent"}, {32, "Synthetic Level One", 1, "BasicAgent"}, {33, "Synthetic Level Four", 4, "BasicAgent"}} {
		index.Agents = append(index.Agents, agents.Agent{ID: a.id, Name: a.name, Level: a.level, Type: a.kind, Division: "Security", CorporationID: 20, Corporation: "Synthetic Corp", FactionID: 10, Faction: "Caldari State", SystemID: 40, System: "Synthetic System", LocationID: 50, Location: "Synthetic Station", Security: &security, Pirate: &pirate})
	}
	store, e := agentStore()
	if e != nil {
		t.Fatal(e)
	}
	if e = store.Install(context.Background(), index); e != nil {
		t.Fatal(e)
	}
	r, _ := spec.Bundled()
	scopes := []string{}
	for _, path := range []string{"/characters/{character_id}/standings", "/characters/{character_id}/skills"} {
		op, _, _ := r.Find(path, "GET")
		for _, requirement := range op.Security {
			scopes = append(scopes, requirement["OAuth2"]...)
		}
	}
	expiry := time.Now().Add(time.Hour)
	if e = m.SaveLogin(context.Background(), auth.Identity{ID: "12345678", Name: "Synthetic Pilot", Scopes: scopes, Expires: expiry}, "synthetic-client", &oauth2.Token{AccessToken: "synthetic-agent-test-access", RefreshToken: "synthetic-refresh", TokenType: "Bearer", Expiry: expiry}); e != nil {
		t.Fatal(e)
	}
	calls := 0
	d.client = func(time.Duration) *esi.Client {
		client := esi.New(time.Second)
		client.HTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.Header.Get("Authorization") != "Bearer synthetic-agent-test-access" {
				t.Fatal("wrong character token")
			}
			body := ""
			switch r.URL.Path {
			case "/characters/12345678/standings":
				body = `[{"from_id":10,"from_type":"faction","standing":5},{"from_id":30,"from_type":"agent","standing":2},{"from_id":31,"from_type":"agent","standing":1}]`
			case "/characters/12345678/skills":
				body = `{"skills":[{"skill_id":3359,"active_skill_level":5,"trained_skill_level":5}]}`
			default:
				t.Fatal("unexpected per-agent request", r.URL.Path)
			}
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})
		return client
	}
	return d, &calls
}
func runAgentCommand(t *testing.T, d dependencies, args ...string) (string, string, error) {
	t.Helper()
	var out, diagnostics bytes.Buffer
	c, e := newCommand(&out, &diagnostics, d)
	if e != nil {
		t.Fatal(e)
	}
	c.SetArgs(args)
	e = c.Execute()
	return out.String(), diagnostics.String(), e
}
func TestAgentsEndToEnd(t *testing.T) {
	d, calls := agentFixture(t)
	out, diagnostics, e := runAgentCommand(t, d, "agents", "division=security")
	if e != nil || diagnostics != "" {
		t.Fatal(e, diagnostics)
	}
	var report agentReport
	if e = json.Unmarshal([]byte(out), &report); e != nil {
		t.Fatal(e)
	}
	if report.Total != 2 || report.CharacterID != 12345678 || report.Source.Build != 123 || *calls != 2 {
		t.Fatal(report, *calls)
	}
	for _, r := range report.Results {
		if r.Agent.Type != "BasicAgent" || r.Agent.Level >= 4 || r.Eligibility.Available == nil || !*r.Eligibility.Available {
			t.Fatal(r)
		}
	}
	out, _, e = runAgentCommand(t, d, "agents", "level=4", "--clone-state", "omega")
	if e != nil {
		t.Fatal(e)
	}
	json.Unmarshal([]byte(out), &report)
	if report.Total != 1 {
		t.Fatal(out)
	}
	if strings.Contains(out, "synthetic-agent-test-access") {
		t.Fatal("credential leakage")
	}
}
func TestAgentKnownShowAndRecommendations(t *testing.T) {
	d, _ := agentFixture(t)
	out, _, e := runAgentCommand(t, d, "agents", "known")
	if e != nil {
		t.Fatal(e)
	}
	var report agentReport
	json.Unmarshal([]byte(out), &report)
	if report.Total != 2 {
		t.Fatal(out)
	}
	for _, r := range report.Results {
		if !r.PersonalStandingRecorded {
			t.Fatal(r)
		}
	}
	out, _, e = runAgentCommand(t, d, "agents", "show", "30", "--output", "md")
	if e != nil || !strings.Contains(out, "Faction raw standing") || !strings.Contains(out, "SDE build") || !strings.Contains(out, "Synthetic Agent") {
		t.Fatal(out, e)
	}
	out, _, e = runAgentCommand(t, d, "agents", "recommend", "--clone-state", "omega")
	if e != nil {
		t.Fatal(e)
	}
	json.Unmarshal([]byte(out), &report)
	if report.Results[0].Agent.ID != 33 || report.Results[0].Recommendation == "" {
		t.Fatal(out)
	}
}
func TestAgentCompactColumnOrder(t *testing.T) {
	d, _ := agentFixture(t)
	out, _, e := runAgentCommand(t, d, "agents", "level=3", "--output", "md")
	if e != nil {
		t.Fatal(e)
	}
	header := strings.Split(out, "\n")[0]
	previous := -1
	for _, name := range []string{"Agent", "Level", "Division", "Corporation", "System", "Security", "Standing", "Available"} {
		pos := strings.Index(header, name)
		if pos <= previous {
			t.Fatal(header)
		}
		previous = pos
	}
	if strings.Contains(out, "eligibility") || strings.Contains(out, "Synthetic Storyline") {
		t.Fatal(out)
	}
}
func TestAgentMissingDirectoryAndBadInputs(t *testing.T) {
	isolateConfig(t)
	out, _, e := execute(t, "agents")
	if e == nil || !strings.Contains(e.Error(), "agents update") || out != "" {
		t.Fatal(out, e)
	}
	for _, args := range [][]string{{"agents", "level=6"}, {"agents", "jumps=5"}, {"agents", "show", "bad"}, {"agents", "--clone-state", "invalid"}} {
		out, _, e = execute(t, args...)
		if e == nil || out != "" {
			t.Fatal(args, out, e)
		}
	}
}
func TestAgentScopeFailuresBeforeNetwork(t *testing.T) {
	d, calls := agentFixture(t)
	out, _, e := runAgentCommand(t, d, "agents", "--character", "23456789")
	if ExitCode(e) != 4 || out != "" || *calls != 0 {
		t.Fatal(out, e, *calls)
	}
}
func TestAgentsHelpIsOffline(t *testing.T) {
	isolateConfig(t)
	out, _, e := execute(t, "agents", "--help")
	if e != nil || !strings.Contains(out, "available=false") || !strings.Contains(out, "update") {
		t.Fatal(out, e)
	}
}
