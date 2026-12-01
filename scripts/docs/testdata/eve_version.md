---
title: "eve version"
editLink: false
---

# eve version

Print build version

```
eve version [flags]
```

## Examples

```
eve version
```

## Options

```
  -h, --help   help for version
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

* [eve](./eve.md)	 - Explore EVE Online's official ESI API

