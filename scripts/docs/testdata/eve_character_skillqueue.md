---
title: "eve character skillqueue"
editLink: false
---

# eve character skillqueue

Get character's skill queue

## Synopsis

Read-only shortcut for `eve api call GetCharactersCharacterIdSkillqueue`.

**Endpoint:** `GET /characters/{character_id}/skillqueue`

**Required scopes:** `esi-skills.read_skillqueue.v1`


**Parameters (`param=value`):**

- `character_id` (path, integer; required; defaults to the selected character)

Use --character to select a profile, --output table for readable output, or
eve api describe GetCharactersCharacterIdSkillqueue for the full contract.

```
eve character skillqueue [param=value ...] [flags]
```

## Examples

```
eve character skillqueue --output table
```

## Options

```
      --all-pages            Collect records using documented page-number, before/after, or legacy ID pagination (bounded)
      --dry-run              Validate and print request without sending
      --header stringArray   Explicit header key=value; Authorization is forbidden
  -h, --help                 help for skillqueue
      --max-pages int        Maximum pages to retrieve (1-1000) (default 100)
      --page int             Page number for documented page parameters
```

## Options inherited from parent commands

```
      --character string                 Character profile name or ID (defaults to EVE_CHARACTER_ID, then active profile)
      --compact                          Emit compact JSON
      --compatibility-date string        Reviewed API date (YYYY-MM-DD) (default "2026-08-18")
      --datasource string                ESI datasource (tranquility) (default "tranquility")
      --jq string                        jq expression applied to JSON before output formatting and table ID resolution
      --jq-timeout duration              Maximum JSON query evaluation time (default 2s)
      --lookup-limit int                 Maximum uncached IDs to look up for a table (0 uses cached names only, maximum 10000) (default 1000)
      --lookup-timeout duration          Total time budget for table name lookups (default 10s)
      --name-cache-ttl duration          TTL for changeable names (0 retains until refresh) (default 24h0m0s)
      --no-cache                         Bypass in-memory HTTP cache
      --output string                    Output: json, jsonl, table, md (markdown), raw (default "json")
      --quiet                            Suppress diagnostics
      --refresh-names                    Refresh names used by API tables, including static names
      --resolve-ids                      Resolve recognized IDs to names in API tables (default true)
      --static-name-cache-ttl duration   TTL for static names (0 retains until refresh)
      --timeout duration                 HTTP request timeout (default 30s)
      --verbose                          Show operation diagnostics without credentials
```

## SEE ALSO

* [eve character](./eve_character.md)	 - Read character data with shortcuts discovered from the ESI specification

