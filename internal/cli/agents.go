package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/neoscrib/eve-cli/internal/agents"
	"github.com/neoscrib/eve-cli/internal/auth"
	"github.com/neoscrib/eve-cli/internal/esi"
	"github.com/neoscrib/eve-cli/internal/names"
	"github.com/neoscrib/eve-cli/internal/output"
	"github.com/neoscrib/eve-cli/internal/spec"
	"github.com/spf13/cobra"
)

func agentStore() (agents.Store, error) {
	dir, e := agents.Directory()
	return agents.Store{Directory: dir}, e
}
func addAgents(root *cobra.Command, r *spec.Registry, o *options) {
	cloneState := "unknown"
	run := func(mode string) func(*cobra.Command, []string) error {
		return func(cmd *cobra.Command, args []string) error { return runAgents(cmd, args, mode, r, o, cloneState) }
	}
	parent := &cobra.Command{Use: "agents [param=value ...]", Short: "Find NPC agents accessible with your character's standings", Long: "Query the local official SDE agent index and evaluate your selected character's ESI standings and active social skills. Filters: level, division, corporation, faction, system, available, security_min/max, standing_min/max, near, jumps, sort, limit, offset. Default: available=true, limit=50. available=false includes inaccessible and indeterminate agents. Special agents are not classified as ordinary repeatable mission agents. Initial setup is explicit: eve agents update.", Example: "eve agents level=3 division=security near=Lustrevik jumps=10 --output table\neve agents available=false corporation=\"Caldari Navy\"", RunE: run("list")}
	root.AddCommand(parent)
	parent.PersistentFlags().StringVar(&cloneState, "clone-state", "unknown", "User-supplied account state: unknown, alpha, omega (ESI does not expose subscription state)")
	parent.AddCommand(&cobra.Command{Use: "show <agent-id>", Short: "Inspect an agent, raw/effective standings, and eligibility", Example: "eve agents show 3010811 --output md", Args: cobra.ExactArgs(1), RunE: run("show")})
	parent.AddCommand(&cobra.Command{Use: "known [param=value ...]", Short: "List agents with recorded personal standings (not mission history)", Example: "eve agents known --output table", Long: "List agents present in the selected character's personal ESI standings. Includes inaccessible and special agents unless available=true is specified. Personal standings do not reveal mission counts, dates, or mission types.", RunE: run("known")})
	parent.AddCommand(&cobra.Command{Use: "recommend [param=value ...]", Short: "Rank agents by access, level, proximity, and corporation progression", Example: "eve agents recommend division=security near=Nein jumps=10 --output table", Long: "Default ranking: access, level descending, shortest SDE stargate distance, useful corporation standing/progression, then a late preference for lower-security high-sec destinations. Default limit=10. Default origin is current character location only when the scope is already granted; near=<system> overrides it, near=none disables it. Routes are shortest static stargate paths, not safe routes. No profitability estimate. Use sort=standing-gap for locked agents first, or sort=jumps for distance.", RunE: run("recommend")})
	parent.AddCommand(&cobra.Command{Use: "progression [param=value ...]", Short: "Find Level 3/4 targets closest to a standings unlock", Long: "Show unavailable and indeterminate ordinary Level 3/4 targets, sorted by standing-gap by default. Includes minimum multi-source standing plans, separate corporation-only gaps, and accessible agents in the same corporation. Regular missions build corporation standings; faction gains require separate storyline or other faction-reward activity. Omega and other restrictions are not removed by a standings plan.", Example: "eve agents progression division=security near=Lustrevik jumps=10 --clone-state omega --output table", RunE: run("progression")})
	var force bool
	var updateTimeout time.Duration
	update := &cobra.Command{Use: "update", Short: "Download the official JSONL SDE and atomically rebuild the agent index", Long: "Explicit setup/update. Downloads CCP's official build manifest, then the JSONL ZIP (currently about 95 MiB) only when the build or local index version changes. Maximum archive size 256 MiB. Streams selected datasets into a compact gzip index and retains the last good index on failures. Progress goes to stderr.", Example: "eve agents update\neve agents update --force --timeout 2m", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		if updateTimeout <= 0 || o.timeout <= 0 {
			return fmt.Errorf("timeouts must be positive")
		}
		store, e := agentStore()
		if e != nil {
			return e
		}
		updater := agents.Updater{Store: store, HTTP: o.dependencies.client(o.timeout).HTTP}
		if !o.quiet {
			updater.Progress = func(message string) { fmt.Fprintln(cmd.ErrOrStderr(), message) }
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), updateTimeout)
		defer cancel()
		index, changed, e := updater.Update(ctx, force)
		if e != nil {
			return e
		}
		return printValue(cmd, o, struct {
			Updated bool              `json:"updated"`
			Agents  int               `json:"agent_count"`
			Source  agents.Provenance `json:"source_data"`
		}{changed, len(index.Agents), index.Provenance})
	}}
	update.Flags().BoolVar(&force, "force", false, "Rebuild even when the official SDE build is unchanged")
	update.Flags().DurationVar(&updateTimeout, "update-timeout", 5*time.Minute, "Total time allowed for SDE download and indexing")
	parent.AddCommand(update)
}
func agentCharacter(ctx context.Context, r *spec.Registry, o *options, index *agents.Index, wantLocation, strictLocation bool) (agents.Character, int64, *esi.Client, error) {
	manager, cfg, e := authManager(o)
	if e != nil {
		return agents.Character{}, 0, nil, e
	}
	profile, e := manager.Selected(ctx, selectedCharacter(o))
	if e != nil {
		return agents.Character{}, 0, nil, credentialsError(e)
	}
	ops := []spec.Operation{}
	for _, path := range []string{"/characters/{character_id}/standings", "/characters/{character_id}/skills"} {
		op, _, e := r.Find(path, "GET")
		if e != nil {
			return agents.Character{}, 0, nil, e
		}
		if !auth.ScopesSatisfied(op.Security, profile.Scopes) {
			return agents.Character{}, 0, nil, &Failure{Code: 4, Err: fmt.Errorf("%s requires scopes %v; reauthorize with eve auth login --scopes <required-scopes>", op.ID, op.Security)}
		}
		ops = append(ops, op)
	}

	var locationOp spec.Operation
	locationStatus := "disabled"
	if wantLocation {
		var err error
		locationOp, _, err = r.Find("/characters/{character_id}/location", "GET")
		locationStatus = "scope_missing"
		if err == nil && auth.ScopesSatisfied(locationOp.Security, profile.Scopes) {
			locationStatus = "available"
		} else {
			if strictLocation {
				return agents.Character{}, 0, nil, &Failure{Code: 4, Err: fmt.Errorf("current-system routing requires the location operation and scope; authorize esi-location.read_location.v1 or supply near=<system>")}
			}
			locationOp = spec.Operation{}
		}
	}
	current, token, e := manager.Access(ctx, profile.ID, cfg.ClientID, false)
	if e != nil {
		return agents.Character{}, 0, nil, credentialsError(e)
	}
	client := o.dependencies.client(o.timeout)
	responses := make([][]byte, 2)
	for i, op := range ops {
		if !auth.ScopesSatisfied(op.Security, current.Scopes) {
			return agents.Character{}, 0, nil, &Failure{Code: 4, Err: fmt.Errorf("refreshed token lacks required scopes for %s; reauthorize", op.ID)}
		}
		req, e := esi.Build(r, op, map[string]string{"character_id": profile.ID}, nil, nil, o.date)
		if e != nil {
			return agents.Character{}, 0, nil, e
		}
		req.Header.Set("Authorization", "Bearer "+token.AccessToken)
		req.RateIdentity = cfg.ClientID + ":" + current.ID
		req.Header.Set("User-Agent", cfg.UserAgent)
		resp, e := client.Do(ctx, req, o.noCache)
		if e != nil {
			return agents.Character{}, 0, nil, fmt.Errorf("%s: %w", op.ID, e)
		}
		responses[i] = resp.Body
	}
	var standings []agents.StandingRecord
	if e = json.Unmarshal(responses[0], &standings); e != nil || standings == nil {
		return agents.Character{}, 0, nil, fmt.Errorf("invalid ESI standings response")
	}
	var skills struct {
		Skills []struct {
			ID     int64 `json:"skill_id"`
			Active *int  `json:"active_skill_level"`
		} `json:"skills"`
	}
	if e = json.Unmarshal(responses[1], &skills); e != nil || skills.Skills == nil {
		return agents.Character{}, 0, nil, fmt.Errorf("invalid ESI skills response")
	}
	levels := map[int64]int{}
	for _, skill := range skills.Skills {
		if skill.Active == nil || *skill.Active < 0 || *skill.Active > 5 {
			return agents.Character{}, 0, nil, fmt.Errorf("ESI skill is missing a valid active skill level")
		}
		levels[skill.ID] = *skill.Active
	}
	social := agents.Skills{Connections: levels[index.SkillIDs["Connections"]], Diplomacy: levels[index.SkillIDs["Diplomacy"]], CriminalConnections: levels[index.SkillIDs["Criminal Connections"]]}
	character, e := agents.NewCharacter(standings, social)

	if e != nil {
		return character, 0, nil, e
	}
	character.LocationStatus = locationStatus
	if locationOp.ID != "" {
		if !auth.ScopesSatisfied(locationOp.Security, current.Scopes) {
			character.LocationStatus = "scope_missing"
			if strictLocation {
				return character, 0, nil, &Failure{Code: 4, Err: fmt.Errorf("refreshed token lacks location scope; supply near=<system> or reauthorize")}
			}
		} else {
			req, err := esi.Build(r, locationOp, map[string]string{"character_id": profile.ID}, nil, nil, o.date)
			if err != nil {
				return character, 0, nil, err
			}
			req.Header.Set("Authorization", "Bearer "+token.AccessToken)
			req.RateIdentity = cfg.ClientID + ":" + current.ID
			req.Header.Set("User-Agent", cfg.UserAgent)
			response, err := client.Do(ctx, req, o.noCache)
			if ctx.Err() != nil {
				return character, 0, nil, ctx.Err()
			}
			if err != nil {
				character.LocationStatus = "request_failed"
				if strictLocation {
					return character, 0, nil, fmt.Errorf("character location: %w", err)
				}
			} else {
				var location struct {
					SystemID int64 `json:"solar_system_id"`
				}
				if json.Unmarshal(response.Body, &location) != nil || location.SystemID <= 0 {
					character.LocationStatus = "invalid_response"
					if strictLocation {
						return character, 0, nil, fmt.Errorf("ESI location omitted a valid solar_system_id")
					}
				} else {
					character.LocationSystemID = location.SystemID
					character.LocationStatus = "character_location"
				}
			}
		}
	}
	id, parseErr := strconv.ParseInt(profile.ID, 10, 64)
	if parseErr != nil {
		return character, 0, nil, fmt.Errorf("invalid selected character ID")
	}
	return character, id, client, e
}

type agentReport struct {
	Proximity   agents.Proximity  `json:"proximity"`
	CloneState  string            `json:"clone_state_assumption"`
	CharacterID int64             `json:"character_id"`
	Source      agents.Provenance `json:"source_data"`
	Skills      agents.Skills     `json:"active_social_skills"`
	Total       int               `json:"total_matches"`
	Offset      int               `json:"offset"`
	Limit       int               `json:"limit"`
	Results     []agents.Result   `json:"results"`
}

func runAgents(cmd *cobra.Command, args []string, mode string, r *spec.Registry, o *options, cloneState string) error {
	switch cloneState {
	case "unknown", "alpha", "omega":
	default:
		return fmt.Errorf("clone-state must be unknown, alpha, or omega")
	}
	if _, e := time.Parse("2006-01-02", o.date); e != nil {
		return fmt.Errorf("compatibility date must be YYYY-MM-DD")
	}
	if o.datasource != "tranquility" {
		return fmt.Errorf("agents supports tranquility only")
	}
	if e := validateNameOptions(o); e != nil {
		return e
	}
	switch o.format {
	case "json", "jsonl", "raw", "table", "md", "markdown":
	default:
		return fmt.Errorf("unsupported output format %q", o.format)
	}
	queryArgs := args
	showID := int64(0)
	if mode == "show" {
		n, e := strconv.ParseInt(args[0], 10, 64)
		if e != nil || n <= 0 {
			return fmt.Errorf("agent ID must be a positive integer")
		}
		showID = n
		queryArgs = nil
	}
	if mode == "known" || mode == "progression" {
		hasAvailable := false
		for _, arg := range args {
			if strings.HasPrefix(arg, "available=") {
				hasAvailable = true
			}
		}
		if !hasAvailable {
			queryArgs = append([]string{"available=false"}, args...)
		}
	}
	query, e := agents.ParseQuery(queryArgs, mode == "recommend")
	if e != nil {
		return e
	}
	if mode == "progression" {
		hasSort, hasLimit := false, false
		for _, arg := range queryArgs {
			hasSort = hasSort || strings.HasPrefix(arg, "sort=")
			hasLimit = hasLimit || strings.HasPrefix(arg, "limit=")
		}
		if !hasSort {
			query.Sort = "standing-gap"
		}
		if !hasLimit {
			query.Limit = 20
		}
		if query.Level != 0 && query.Level != 3 && query.Level != 4 {
			return fmt.Errorf("progression targets must be level 3 or 4")
		}
	}
	store, e := agentStore()
	if e != nil {
		return e
	}
	index, e := store.Load()
	if e != nil {
		return e
	}
	graph, e := agents.NewGraph(index.Systems)
	if e != nil {
		return e
	}
	proximity := agents.Proximity{Status: "unavailable", Policy: "shortest_sde_stargate_path", MaxJumps: query.MaxJumps}
	if query.Near != "" && query.Near != "current" && query.Near != "none" {
		system, err := graph.Resolve(query.Near)
		if err != nil {
			return err
		}
		proximity.Origin = &agents.Origin{SystemID: system.ID, Name: system.Name, Source: "near"}
		proximity.Status = "explicit"
	}
	wantLocation := query.Near == "" || query.Near == "current"
	strictLocation := query.Near == "current" || ((query.MaxJumps != nil || query.Sort == "jumps") && wantLocation)
	character, characterID, client, e := agentCharacter(cmd.Context(), r, o, index, wantLocation, strictLocation)
	if e != nil {
		return e
	}
	if query.Near == "none" {
		proximity.Status = "disabled"
	} else if proximity.Origin == nil {
		proximity.Status = character.LocationStatus
		if character.LocationSystemID > 0 {
			system, err := graph.Resolve(strconv.FormatInt(character.LocationSystemID, 10))
			if err != nil {
				proximity.Status = "origin_not_in_sde"
				if strictLocation {
					return fmt.Errorf("current system is absent from SDE topology; run eve agents update or supply near=<system>")
				}
			} else {
				proximity.Origin = &agents.Origin{SystemID: system.ID, Name: system.Name, Source: "character_location"}
				proximity.Status = "character_location"
			}
		}
	}
	if query.MaxJumps != nil && proximity.Origin == nil {
		return fmt.Errorf("jumps requires a known origin; supply near=<system> or authorize character location")
	}
	if mode == "recommend" && proximity.Origin == nil && query.Near != "none" && !o.quiet {
		fmt.Fprintln(cmd.ErrOrStderr(), "Proximity unavailable; supply near=<system> or grant the location scope for distance-aware ranking.")
	}
	character.CloneState = cloneState
	results := []agents.Result{}
	add := func(a agents.Agent) {
		_, known := character.Agents[a.ID]
		evaluation := character.Evaluate(a)
		result := agents.Result{Agent: a, Eligibility: evaluation, PersonalStandingRecorded: known}
		results = append(results, result)
	}
	if mode == "show" {
		a, found := index.Find(showID)
		if !found {
			if _, known := character.Agents[showID]; !known {
				return fmt.Errorf("agent %d absent from SDE directory and personal standings; run eve agents update", showID)
			}
			a = agents.Agent{ID: showID, Name: fmt.Sprintf("Unknown agent %d", showID), Type: "MissingSDEAgent"}
		}
		add(a)
		for _, other := range index.Agents {
			if other.ID != showID {
				if e = cmd.Context().Err(); e != nil {
					return e
				}
				add(other)
			}
		}
	} else {
		for _, a := range index.Agents {
			if e = cmd.Context().Err(); e != nil {
				return e
			}
			add(a)
		}
		if mode == "known" {
			ids := make([]int64, 0, len(character.Agents))
			for id := range character.Agents {
				ids = append(ids, id)
			}
			sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
			for _, id := range ids {
				if _, ok := index.Find(id); !ok {
					add(agents.Agent{ID: id, Name: fmt.Sprintf("Unknown agent %d", id), Type: "MissingSDEAgent"})
				}
			}
		}
	}

	if e = agents.ApplyDistances(cmd.Context(), results, graph, proximity.Origin); e != nil {
		return e
	}
	agents.BuildProgression(results, query)
	if mode == "recommend" {
		for i := range results {
			results[i].Recommendation = agents.ExplainRecommendation(results[i])
		}
	}
	// Names for removed/unindexed agents use one bounded public resolver pass;
	// no agent metadata or mission history is inferred from a resolved name.
	keys := []names.Key{}
	for _, result := range results {
		if result.Agent.Type == "MissingSDEAgent" {
			keys = append(keys, names.Key{Kind: "character", ID: strconv.FormatInt(result.Agent.ID, 10)})
		}
	}
	if len(keys) > 0 && o.resolveIDs {
		cfg, e := authConfig()
		if e != nil {
			return e
		}
		resolver, e := nameResolver(r, client, o, "en", cfg.UserAgent)
		if e == nil {
			ctx, cancel := context.WithTimeout(cmd.Context(), o.lookupTimeout)
			resolved, _ := resolver.Resolve(ctx, keys)
			cancel()
			if e = cmd.Context().Err(); e != nil {
				return e
			}
			for i := range results {
				key := names.Key{Kind: "character", ID: strconv.FormatInt(results[i].Agent.ID, 10)}
				if name, ok := resolved[key]; ok {
					results[i].Agent.Name = name
				}
			}
		}
	}
	if mode == "show" {
		detail := struct {
			Proximity   agents.Proximity  `json:"proximity"`
			CloneState  string            `json:"clone_state_assumption"`
			CharacterID int64             `json:"character_id"`
			Source      agents.Provenance `json:"source_data"`
			Skills      agents.Skills     `json:"active_social_skills"`
			Result      agents.Result     `json:"result"`
		}{proximity, cloneState, characterID, index.Provenance, character.Skills, results[0]}
		if o.query != nil {
			return printValue(cmd, o, detail)
		}
		if tabular(o.format) {
			return agentDetail(cmd, o, detail.Result, index.Provenance, cloneState, proximity)
		}
		return printValue(cmd, o, detail)
	}
	candidates := results
	if mode == "known" {
		candidates = []agents.Result{}
		for _, result := range results {
			if result.PersonalStandingRecorded {
				candidates = append(candidates, result)
			}
		}
	}
	if mode == "progression" {
		candidates = []agents.Result{}
		for _, result := range results {
			if result.Agent.Regular() && (result.Agent.Level == 3 || result.Agent.Level == 4) && (result.Eligibility.Available == nil || !*result.Eligibility.Available) {
				candidates = append(candidates, result)
			}
		}
	}
	selected, total := query.Select(candidates)
	report := agentReport{proximity, cloneState, characterID, index.Provenance, character.Skills, total, query.Offset, query.Limit, selected}
	if o.query != nil {
		return printValue(cmd, o, report)
	}
	if tabular(o.format) {
		return agentTable(cmd, o, selected, mode == "progression" || query.Sort == "standing-gap")
	}
	if o.format == "jsonl" {
		for _, result := range selected {
			if e = printValue(cmd, o, struct {
				Proximity   agents.Proximity `json:"proximity"`
				CloneState  string           `json:"clone_state_assumption"`
				CharacterID int64            `json:"character_id"`
				Build       int64            `json:"sde_build"`
				Rules       string           `json:"rules_version"`
				agents.Result
			}{proximity, cloneState, characterID, index.Provenance.Build, index.Provenance.Rules, result}); e != nil {
				return e
			}
		}
		return nil
	}
	return printValue(cmd, o, report)
}
func tabular(format string) bool { return format == "table" || format == "md" || format == "markdown" }
func agentSecurity(value *float64) string {
	if value == nil {
		return "unknown"
	}
	return fmt.Sprintf("%.2f", *value)
}
func agentTable(cmd *cobra.Command, o *options, results []agents.Result, showGap bool) error {
	rows := []map[string]any{}
	for _, r := range results {
		available := "Unknown"
		if r.Eligibility.Available != nil {
			available = strconv.FormatBool(*r.Eligibility.Available)
		}
		standing := fmt.Sprintf("%.2f", r.Eligibility.Best)
		if r.Eligibility.BestMaximum != r.Eligibility.Best {
			standing = "at least " + standing
		}

		jumps := "Unknown"
		if r.Jumps != nil {
			jumps = strconv.Itoa(*r.Jumps)
		} else if r.RouteStatus == "unreachable" {
			jumps = "Unreachable"
		}
		gap := "n/a"
		if r.Eligibility.GapStatus == "exact" {
			gap = fmt.Sprintf("%.4g", r.Eligibility.Gap)
			if r.Eligibility.GapExclusive {
				gap = "> " + gap
			}
		} else if r.Eligibility.GapStatus == "bounded" && r.Eligibility.GapMinimum != nil {
			gap = fmt.Sprintf("%.4g..%.4g", *r.Eligibility.GapMinimum, r.Eligibility.Gap)
		}
		path := ""
		if r.Progression != nil && r.Progression.CorporationGap != nil && (*r.Progression.CorporationGap > 0 || r.Progression.CorporationGapExclusive) && len(r.Progression.TrainingAgents) > 0 {
			a := r.Progression.TrainingAgents[0]
			corpGap := fmt.Sprintf("%.4g", *r.Progression.CorporationGap)
			if r.Progression.CorporationGapExclusive {
				corpGap = "> " + corpGap
			}
			path = fmt.Sprintf("Corp missions: %s (%d); corp gap %s", a.Name, a.AgentID, corpGap)
		} else if r.Eligibility.Gap > 0 || r.Eligibility.GapExclusive {
			path = r.Eligibility.Improve
		}
		rows = append(rows, map[string]any{"agent": fmt.Sprintf("%s (%d)", r.Agent.Name, r.Agent.ID), "level": r.Agent.Level, "division": r.Agent.Division, "corporation": r.Agent.Corporation, "system": r.Agent.System, "jumps": jumps, "security": agentSecurity(r.Agent.Security), "standing": standing, "available": available, "gap": gap, "source": r.Eligibility.GapSource, "progression": path})

	}
	b, e := json.Marshal(rows)
	if e != nil {
		return e
	}
	columns := []string{"agent", "level", "division", "corporation", "system", "jumps", "security", "standing", "available"}
	if showGap {
		columns = append(columns, "gap", "source", "progression")
	}
	return output.WriteTable(cmd.OutOrStdout(), b, output.TableOptions{Markdown: o.format != "table", Columns: columns})
}
func agentDetail(cmd *cobra.Command, o *options, result agents.Result, p agents.Provenance, cloneState string, proximity agents.Proximity) error {
	a, e := result.Agent, result.Eligibility
	rows := []map[string]any{}
	add := func(field string, value any) { rows = append(rows, map[string]any{"field": field, "value": value}) }
	add("Agent", a.Name)
	add("Agent ID", a.ID)
	add("Agent type", a.Type)
	add("Level", a.Level)
	add("Division", a.Division)
	add("Corporation", a.Corporation)
	add("Corporation ID", a.CorporationID)
	add("Faction", a.Faction)
	add("Faction ID", a.FactionID)
	add("System", a.System)
	add("System ID", a.SystemID)
	if proximity.Origin != nil {
		add("Origin", proximity.Origin.Name)
		add("Origin source", proximity.Origin.Source)
	}
	if result.Jumps != nil {
		add("Stargate jumps", *result.Jumps)
	}
	add("Route status", result.RouteStatus)
	add("Route policy", proximity.Policy)
	add("Location", a.Location)
	add("Location ID", a.LocationID)
	add("Security", agentSecurity(a.Security))
	for _, source := range []struct {
		name  string
		value agents.Standing
	}{{"Faction", e.Faction}, {"Corporation", e.Corporation}, {"Agent", e.Agent}} {
		if source.value.Raw == nil {
			add(source.name+" raw standing", "No recorded standing")
		} else {
			add(source.name+" raw standing", *source.value.Raw)
		}
		if source.value.Effective != nil {
			add(source.name+" effective standing", *source.value.Effective)
		} else if source.value.Raw == nil {
			add(source.name+" effective standing", "No relationship; neutral for thresholds (no skill bonus)")
		} else {
			add(source.name+" effective standing", fmt.Sprintf("Indeterminate: %.8g to %.8g", source.value.Minimum, source.value.Maximum))
		}
		add(source.name+" modifier", source.value.Modifier)
	}
	add("Required standing", e.Required)
	add("Status", e.Status)
	add("Reason", e.Reason)
	add("Requires Omega", e.RequiresOmega)
	add("Clone state assumption", cloneState)
	add("Standing gap", e.Gap)
	add("Standing gap status", e.GapStatus)
	if e.GapMinimum != nil {
		add("Minimum possible gap", *e.GapMinimum)
	}
	add("Standing gap source", e.GapSource)
	add("Qualifying source after improvements", e.QualifyingSource)
	for _, change := range e.Changes {
		qualifier := "at least"
		if change.Exclusive {
			qualifier = "strictly above"
		}
		add(change.Source+" improvement", fmt.Sprintf("%.6g effective points (%s %.6g)", change.Gap, qualifier, change.To))
	}
	if result.Progression != nil {
		p := result.Progression
		if p.CorporationGap != nil {
			add("Corporation-only gap", *p.CorporationGap)
			add("Corporation gap is exclusive", p.CorporationGapExclusive)
			if p.CorporationTarget != nil {
				add("Corporation effective target", *p.CorporationTarget)
			}
		}
		for _, trainer := range p.TrainingAgents {
			add("Accessible corporation agent", fmt.Sprintf("%s (%d), Level %d %s in %s", trainer.Name, trainer.AgentID, trainer.Level, trainer.Division, trainer.System))
		}
		for _, advice := range p.Advice {
			add("Progression advice", advice)
		}
		for _, goal := range []*agents.UnlockTarget{p.Level3, p.Level4} {
			if goal != nil {
				add(fmt.Sprintf("Level %d corporation goal", goal.Level), fmt.Sprintf("%s (%d): %.6g effective corporation points", goal.Name, goal.AgentID, goal.CorporationGap))
			}
		}
	}
	add("Standing gap is exclusive", e.GapExclusive)
	add("Improve", e.Improve)
	add("SDE build", p.Build)
	add("SDE source", p.Source)
	add("SDE updated", p.UpdatedAt.Format(time.RFC3339))
	add("Rules version", p.Rules)
	add("History limitation", "Personal standings are not a mission-history record")
	b, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	return output.WriteTable(cmd.OutOrStdout(), b, output.TableOptions{Markdown: o.format != "table", Columns: []string{"field", "value"}})
}
