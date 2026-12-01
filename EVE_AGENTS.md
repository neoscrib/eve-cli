# Implement NPC Agent Discovery in eve-cli

You are working in an existing Go CLI project, `eve-cli`, which provides access to EVE Online's official ESI API.

Implement a new high-level command:

```bash
eve agents
```

Its purpose is to discover NPC mission agents, determine which agents the authenticated character can access, and present actionable recommendations for mission running.

## 1. First inspect the repository

Before implementing anything:

- Read `AGENTS.md` and follow all repository conventions.
- Inspect the existing Cobra/CLI architecture, configuration, authentication, ESI client, caching, output formatting, and character-selection logic.
- Reuse existing functionality instead of creating parallel implementations.
- Preserve the existing generic `eve api` commands.
- Identify the existing approach to name resolution, including `/universe/names`.
- Follow the repository's current testing and error-handling conventions.

Do not assume a particular internal architecture until you've inspected the code.

## 2. Static agent directory

The ESI API does not expose a complete NPC agent directory. Implement a static-data-backed agent repository using CCP's official EVE Static Data Export (SDE).

Find and use the current official SDE distribution and format. Do not assume that legacy SQLite, YAML, or CSV exports are still available or current.

The directory should include, where available:

- Agent ID and name
- Agent level
- Agent division (Security, Mining, Distribution, Research, etc.)
- NPC corporation ID and name
- Faction ID and name
- Solar system ID and name
- Station or location ID and name
- Solar system security status
- Relevant agent availability restrictions

Prefer an officially published data source and document its provenance, version, and update procedure.

Do not hardcode a manually maintained list of agents.

The SDE may require downloading and preprocessing. Design a compact, indexed local data store suitable for repeated CLI queries.

Provide an explicit update command, for example:

```bash
eve agents update
```

The update process should:

- Download official data from a documented source.
- Validate download and parsing results.
- Build the new index in a temporary location.
- Atomically replace the existing index only after successful validation.
- Record the SDE build/version and last-update timestamp.
- Reuse the existing cache/configuration conventions.
- Avoid unnecessary downloads.
- Preserve the last known-good index if an update fails.

If automatic initial setup is appropriate, make it predictable and clearly communicate the download size and behavior.

## 3. Character standings integration

Use the authenticated character's ESI standings endpoint:

`GetCharactersCharacterIdStandings`

Combine the standings with the local NPC agent directory.

Support faction, corporation, and personal agent standings.

The ESI standings response contains base standings, not necessarily the effective standings shown in-game.

Retrieve the character's relevant skills using:

`GetCharactersCharacterIdSkills`

Account for:

- Connections
- Diplomacy
- Criminal Connections, where applicable

Use the actual current EVE standings mechanics. Verify the formulas and applicable NPC categories rather than applying one modifier indiscriminately.

For example, Connections V normally modifies positive standings as:

```text
effective = base + (10 - base) × 0.04 × skillLevel
```

Handle zero, negative, and missing standings correctly. Distinguish a genuinely recorded zero standing from no standing entry, and verify which modifiers apply.

Use precise floating-point values internally and round only for display.

## 4. Determine agent accessibility

Implement a reusable eligibility evaluator that determines whether the selected character can request missions from an agent.

Normal mission-agent standing requirements are generally:

| Level | Required standing |
|---|---|
| 1 | None |
| 2 | 1.0 |
| 3 | 3.0 |
| 4 | 5.0 |
| 5 | 7.0 |

Verify these against current game mechanics.

Eligibility should account for:

- Effective faction standing
- Effective corporation standing
- Effective personal agent standing
- The rule that an eligible standing from any applicable source may grant access
- Disqualifying negative standings and other applicable restrictions
- Exceptional agent types, including storyline, career, epic-arc, factional warfare, research, and other special agents

Do not incorrectly classify special agents as ordinary repeatable mission agents.

Represent results explicitly, for example:

```go
type AgentEligibility struct {
    Available        bool
    RequiredStanding float64
    EffectiveFaction *float64
    EffectiveCorp    *float64
    EffectiveAgent   *float64
    BestStanding     float64
    Reason           string
}
```

Adapt this structure to existing project conventions.

For unavailable agents, calculate the standing gap and identify the most practical applicable standing to improve.

Distinguish between known-ineligible and indeterminate cases when data is incomplete.

## 5. CLI interface

Support commands such as:

```bash
# All currently available agents
eve agents

# Available Level 3 security agents
eve agents level=3 division=security

# Include inaccessible agents
eve agents available=false

# Agents belonging to a corporation
eve agents corporation="Caldari Navy"

# Filter by faction
eve agents faction="Caldari State"

# Filter by system
eve agents system="Jita"

# Inspect a particular agent
eve agents show 3010811

# Inspect agents with existing personal standings
eve agents known

# Refresh static data
eve agents update
```

Follow the existing CLI's parameter conventions, including `param=value` syntax where appropriate.

Allow sensible combinations of filters.

Consider additional filters:

- `security_min`
- `security_max`
- `standing_min`
- `standing_max`
- `sort`
- `limit`
- `near` or `jumps`, if existing route infrastructure supports it

Do not introduce a complicated route-planning subsystem solely for this feature.

Ensure the command works with the existing global character-selection mechanism.

## 6. Output formatting

Reuse the existing output framework.

Support at least:

```bash
eve agents --output table
eve agents --output md
eve agents --output json
```

If the project supports other output formats, integrate with those as appropriate.

Default columns should be useful and compact:

| Agent | Level | Division | Corporation | System | Security | Standing | Available |
|---|---|---|---|---|---|---|---|

The `Standing` column should indicate the relevant effective standing used to establish eligibility.

For JSON output, provide structured, machine-readable data with stable field names and numeric IDs. Include enough information for automation and downstream consumers to make their own decisions.

Avoid embedding formatted strings where numeric or boolean fields are more appropriate.

The detailed agent view should display:

- Agent identity and affiliation
- Level and division
- Location
- Relevant raw and effective standings
- Required standing
- Availability determination and explanation
- Standing gap, when applicable
- Source-data version

## 7. Useful recommendations

Provide a way to find promising mission agents.

For example:

```bash
eve agents recommend division=security
```

Rank candidates using transparent, deterministic criteria, such as:

1. Currently accessible agents.
2. Highest available mission level.
3. Suitable system security status.
4. Existing positive standings.
5. Proximity, only if reliable route data is available.

Do not claim an agent is more profitable solely because of its corporation or mission level.

If a meaningful LP-store profitability comparison is desired, leave that for a future feature requiring market prices and LP-store offer data.

Explain why agents were recommended.

## 8. Agent history and personal standings

Implement:

```bash
eve agents known
```

This should list agents with personal standings recorded in ESI, enriched with static metadata.

For example, a character might have:

```text
Toiniainen Omu (3010811): 10.0 personal standing
Nientunin Vataseri (3016775): 4.05
```

Resolve their corporation, division, level, and location.

Importantly, **a personal standing is not a mission-history record**. Do not infer exact mission counts, completion dates, or mission types from standings alone.

## 9. Performance and reliability

- Cache SDE data locally.
- Respect ESI caching and rate limits.
- Avoid an ESI request per agent.
- Use existing HTTP and authentication abstractions.
- Support large agent datasets without excessive memory use.
- Make static data queries efficient.
- Use context cancellation for network and long-running operations.
- Return actionable errors for missing data, expired authentication, and download failures.
- Avoid silently returning misleading eligibility results.

## 10. Tests

Add unit and integration-style tests covering:

- Connections V standing calculation.
- Diplomacy standing calculation.
- Missing and zero standings.
- Agent, corporation, and faction eligibility.
- Disqualifying negative standings.
- Level 1–5 thresholds.
- Special-agent exclusions.
- Filtering, sorting, and pagination/limits.
- SDE parsing and indexing.
- Failed downloads and atomic update behavior.
- Output formatting.
- Existing command regression behavior.

Use fixtures and mocked HTTP responses rather than requiring live ESI credentials.

## 11. Documentation

Update the README and CLI help with:

- Installation and initial data setup.
- SDE provenance and update instructions.
- Command examples.
- Explanation of raw versus effective standings.
- Eligibility limitations.
- Authentication scopes required.
- Cache behavior.

## 12. Deliverables

Implement the feature completely, not merely a design proposal.

After implementation:

1. Run formatting, linting, and tests.
2. Fix failures.
3. Summarize the architecture and data source.
4. Show working CLI examples.
5. Document any remaining limitations or assumptions.

Prioritize correctness of agent eligibility over adding optional features.

Do not make unrelated architectural changes, and do not overwrite or discard existing uncommitted work.