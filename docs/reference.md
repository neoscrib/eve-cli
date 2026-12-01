# Command and behavior reference

See the [README](../README.md) for installation, first login, and Docker setup.
This reference covers parameter handling, output, configuration, authentication,
and NPC agent discovery in more detail.

## Character shortcuts

```sh
eve character skills --output table
eve character skillqueue --output table
eve character wallet --compact
eve character assets page=2 --character 'Your Pilot Name'
eve character assets --all-pages --max-pages 20
eve character portrait character_id=12345678
eve character wallet journal --all-pages --max-pages 20
eve character wallet transactions from_id=YOUR_TRANSACTION_ID
eve character mail get mail_id=YOUR_MAIL_ID
eve character contracts items contract_id=YOUR_CONTRACT_ID
eve character calendar attendees event_id=YOUR_EVENT_ID
eve character industry jobs include_completed=true
eve character get character_id=12345678
eve character --help
```

The singular `character` family discovers unambiguous GET operations beneath
`/characters` in the loaded specification, including nested resources. Resource
underscores become hyphens in command names, such as `agents-research`. Literal
route segments form subcommands; a trailing path parameter adds a `get` subcommand,
using the same rules as the other read families. For example,
`/characters/{character_id}/calendar/{event_id}/attendees` becomes
`character calendar attendees event_id=...`, and
`/characters/{character_id}/mail/{mail_id}` becomes `character mail get mail_id=...`.
A spec update can add, remove, or change a shortcut; its operation ID, parameters, and
security requirements always come from that registry. Conflicting normalized
names are omitted rather than resolved arbitrarily. `eve api` remains available
for every documented operation, including writes.

Shortcuts preserve the generic dispatcher's behavior and output. Use positional
`param=value` arguments, `--character` for profile selection, `--dry-run` for a
redacted preview, and `--output`/`--jq` for formatting and filtering. Pagination
flags only work when documented by the underlying operation. Public lookups need
an explicit character ID or `--character`; protected lookups default to the active
profile. Each shortcut's `--help` includes its method/path, operation ID, scopes,
and path/query parameter types. Parameter completion is available offline.

Nested resource IDs are never filled from the selected profile. Replace
`YOUR_MAIL_ID`, `YOUR_CONTRACT_ID`, and `YOUR_EVENT_ID` with IDs obtained from the
corresponding list commands. Parent commands remain callable when they also have
children: `character wallet` returns the balance, `character wallet journal`
retrieves journal entries, and `character mail` lists mail headers. Wallet
transactions accept the documented `from_id` cursor explicitly. Replace
`YOUR_TRANSACTION_ID` with a returned transaction ID to request older entries,
or use `--all-pages` for bounded automatic pagination. `character get character_id=...` is a public
lookup and does not attach bearer credentials.

The plural `characters` family continues to manage local profiles. No shortcut
can modify the skill queue; its documented ESI operation is read-only.

## Corporation, market, and universe shortcuts

```sh
eve corporation get corporation_id=1000033
eve corporation contacts labels corporation_id=YOUR_CORPORATION_ID
eve corporation wallets journal corporation_id=YOUR_CORPORATION_ID division=1 --all-pages
eve market orders region_id=10000002 order_type=sell type_id=34 --page 1
eve market groups
eve market groups get market_group_id=4
eve universe regions
eve universe types get type_id=34
eve universe systems get system_id=30000142
eve universe system-jumps
```

These families discover every GET operation beneath `/corporations`, `/markets`,
and `/universe` in the loaded registry. Their command paths follow a reproducible
rule: remove the family prefix and path-parameter segments, turn each remaining
literal segment into a subcommand, replace underscores with hyphens, and append
`get` when the route ends in a path parameter. For example:

| ESI route | Shortcut |
| --- | --- |
| `/corporations/{corporation_id}` | `corporation get corporation_id=...` |
| `/corporations/{corporation_id}/wallets/{division}/journal` | `corporation wallets journal corporation_id=... division=...` |
| `/markets/{region_id}/orders` | `market orders region_id=... order_type=...` |
| `/universe/types` | `universe types` |
| `/universe/types/{type_id}` | `universe types get type_id=...` |

A catalog command can be invoked directly even when it has detail subcommands.
Conflicting normalized command paths are omitted; use the universal `api` family
for those operations instead. Writes do not become shortcuts. The shared command
builder derives parameters, scope help, and completion from the same operation
used by the dispatcher, preserving authentication, validation, pagination, and
output behavior.

All path IDs in these three families must be supplied explicitly. In particular,
`--character` selects the authorizing profile and never supplies a corporation ID
or a character ID embedded inside a corporation route. Only protected character
routes use the selected character as their implicit target. ESI enforces
corporation roles and structure access in addition to OAuth scopes; the CLI does
not infer those permissions. Public operations never attach bearer credentials.

## Discover and call the API

```sh
eve --help
eve api list filter=skills
eve api describe GetCharactersCharacterIdSkills
eve api get /status
eve api call GetAlliances --compact
eve api get /markets/10000002/orders order_type=sell type_id=34 page=1
eve api post /universe/names --body '[34,35,36]'
eve api post /universe/names --body-file ids.json --dry-run
printf '[34,35,36]' | eve api post /universe/names --body-file -
eve api get /characters/12345678/skills --dry-run
```

Operation IDs, parameters, scope requirements, request schemas, and response
schemas come from the bundled specification. IDs are case-sensitive and use the
current OpenAPI names, such as `GetCharactersCharacterIdSkills`. Paths with more
than one HTTP method require a method-specific command or an operation ID.
`api describe` includes referenced components needed to interpret its schemas.

Positional arguments use **`param=value`**, splitting at the first `=`. Global
options use flags such as **`--output json`**. Values containing shell metacharacters
should be quoted. Repeated keys retain their order and represent array elements;
comma-separated array shorthand is deliberately not interpreted.

Do not supply a path ID twice: either embed it in a concrete path or provide it as
`path.region_id=...` with the template path:

```sh
eve api get '/markets/{region_id}/orders' path.region_id=10000002 order_type=sell
eve api get '/characters/{character_id}/skills' --character 12345678 --dry-run
```

`path.`, `query.`, and `header.` namespaces disambiguate parameter names.
Unqualified keys must match exactly one parameter. `--character` selects a profile by name or ID; `EVE_CHARACTER_ID` selects by ID
when the flag is absent. The active profile is the final default for protected
operations. Only a missing `character_id` path parameter is filled; corporation
and other IDs are never inferred. An explicit character path ID must match the
selected profile for protected operations. Public requests do not attach tokens.
Object bodies also accept the explicit `body.field=value` namespace described
below. Complete bodies supplied through `--body` or `--body-file` use JSON syntax,
including quotes around JSON strings; numeric IDs retain integer precision.
Required parameters and JSON bodies are validated against their schemas using
JSON Schema 2020-12, with format assertions enabled. See the validation policy
below for supported formats and operational limits.

Explicit `api post`, `api put`, `api delete`, and `api call` invocations authorize
that API request without a confirmation prompt. Inspect writes with `--dry-run`.
Write methods are not retried. Protected writes require the selected character and the documented scopes. No arbitrary host or unregistered raw-path mode is available.

### Schema validation and coverage

The CLI uses a pinned [JSON Schema validator](https://github.com/santhosh-tekuri/jsonschema)
with draft 2020-12 semantics. Validation includes exact numeric bounds and
multiples, enums/const, array uniqueness, nested required fields, typed additional
properties, compositions, conditional/dependent rules, and unevaluated properties.
For uniqueness and enum comparisons, `1` and `1.0` are the same numeric value;
adjacent large integer IDs remain distinct. Schema numbers and body numbers retain
decimal precision rather than passing through floating-point conversions.

Known string formats, including UUID, date, and date-time, are asserted. OpenAPI
`int32`/`int64` ranges and finite `double` values are also checked. Unknown formats
remain annotations. Positional integer parameters and integer `body.field`
assignments retain the CLI's signed 64-bit integer-literal syntax. Complete JSON
bodies use JSON Schema's mathematical integer semantics, within any documented
format/range constraints. Defaults are never filled automatically.

All schema loading is local: validation cannot fetch an external schema or read
an arbitrary file. Compiled validators are reused within a registry. Schema or
value nesting is limited to 64 levels; numeric literals are limited to 1024
characters and exponent magnitude 4096. These bounds limit validation work.
Patterns use Go's regular-expression engine; unsupported regex syntax or invalid
schemas produce an explicit validation error. Error diagnostics name the JSON
path and failed rule without echoing the rejected value.

Offline conformance tests enumerate every operation in the bundled snapshot and
require a successful representative request with all path/query/header parameters
and body properties, including optional ones. They check operation resolution,
description, URL/header/body serialization, and rejection of missing required
inputs. A validation failure is never counted as successful endpoint coverage.
The tests build requests only: they do not contact ESI or perform game writes,
and schema validity does not prove character permissions or game-specific rules.

### Body field arguments

Object request bodies support `body.field=value` arguments derived from the
operation's JSON schema. Use `eve api describe OPERATION` to inspect properties
and requirements. Operation and body-field completion work offline.

```sh
# All examples preview writes; removing --dry-run sends the request.
eve api post /characters/12345678/mail/labels \
  'body.name=CLI label' 'body.color=#ffffff' --dry-run
eve api put /characters/12345678/mail/42 \
  body.read=true body.labels=3 body.labels=1 --dry-run
eve api post /characters/12345678/mail \
  'body.subject=Synthetic message' 'body.body=Text can contain a=b' \
  'body.recipients=[{"recipient_id":23456789,"recipient_type":"character"}]' \
  --dry-run
```

Replace example character, mail, and label IDs with IDs from your own data.
Protected writes require the matching selected profile and the scopes documented
by ESI. Field assignments grant no additional authority or scopes.

| Schema type | Argument value |
| --- | --- |
| String | Literal text, including `true`, `null`, JSON-looking text, or additional `=` characters. Do not add JSON quotes unless the quotes belong in the string. |
| Integer / number | A JSON number, validated against the field schema. Integer IDs retain signed 64-bit precision. |
| Boolean / null | JSON `true` / `false`, or `null` for a field explicitly typed as null. |
| Array of scalars | Repeat the field for each element in order, such as `body.labels=3 body.labels=1`. Commas remain part of a string value. |
| Object / array of objects | One explicit JSON value, validated against the schema. |

Dots traverse explicitly documented object properties: `body.location.x=1.5`
means a property `x` inside an object `location` when that shape exists in the
operation's schema. The CLI does not invent missing properties. Unknown fields,
array indexes, dynamic dictionary paths, literal dotted property names, ambiguous
composed/union schemas, and paths deeper than 64 fields require a complete JSON
body instead. Body fields always need the `body.` prefix; unqualified arguments
continue to refer to path/query/header parameters.

Scalar fields cannot repeat. A parent object assignment cannot be combined with
an assignment to one of its descendants, in either order. Do not combine any field
assignment with `--body` or `--body-file`, even an empty input. Required properties,
enums, types, and the existing schema constraints are checked after the body is
assembled; defaults are not inserted automatically. Malformed requests fail before
HTTP dispatch. Generated bodies are limited to 32 MiB.

Use a complete JSON body for root arrays or scalars, empty scalar arrays,
unsupported schema shapes, and complex documents. For example, to clear all mail
labels while retaining an explicit read flag:

```sh
eve api put /characters/12345678/mail/42 --body '{"labels":[],"read":true}' --dry-run
```

`--body-file -` continues to read complete JSON from stdin. Single-page output,
write confirmation policy, authentication, and retry behavior are unchanged.

## Output and automation

JSON is pretty-printed by default. `--compact` emits a single line. Diagnostics go
to stderr; JSON stdout contains no banners. Empty responses become JSON `null`;
`--output raw` preserves the response bytes, including empty or non-JSON bodies.

```sh
eve api get /status --compact | jq '.players'
eve api get /alliances --output jsonl
eve api get /markets/10000002/orders order_type=sell type_id=34 --output table
eve api get /markets/10000002/orders order_type=sell type_id=34 \
  --all-pages --max-pages 20 | jq 'length'
```

`--page N` supplies the documented `page` query parameter. `--all-pages` supports
array endpoints with page-number parameters and `X-Pages` response headers, plus
modern cursor envelopes and legacy wallet/mail ID cursors described below.
Numbered pagination starts at page 1.
Requests run sequentially and default to at most 100 pages (hard maximum 1000).
A response is limited to 32 MiB; raw aggregate bytes and the serialized result are
limited to 64 MiB. Failures emit no partial result.
JSONL is emitted after successful aggregation, not streamed. Table output accepts
objects, arrays of objects, and scalar arrays. A response containing one array of
objects (such as character skills) is displayed as rows with scalar metadata
repeated. Multiple arrays remain JSON cells to avoid ambiguous flattening.
YAML output is not implemented. Use embedded `--jq` filtering as described below,
or pipe JSON into an external `jq` when you need its CLI-specific features.

Exit codes are stable:

| Code | Meaning |
| --- | --- |
| 0 | Success |
| 1 | Reserved internal failure |
| 2 | Usage, validation, configuration, or output error |
| 3 | Missing/invalid credentials (also HTTP 401) |
| 4 | Missing scopes/forbidden (HTTP 403) |
| 5 | Transport error or cancellation |
| 6 | ESI HTTP error |
| 7 | Pagination failure; no partial stdout |

Cobra provides `eve completion bash`, `zsh`, `fish`, and `powershell`. API operation
and parameter completions are derived from the same registry. Use standard `--`
to stop flag parsing.

### Cursor pagination

Modern cursor listings support `--all-pages` through both the universal API and
read shortcuts:

```sh
eve api get /freelance-jobs limit=100 --all-pages --max-pages 20
eve corporation projects corporation_id=YOUR_CORPORATION_ID \
  --all-pages --max-pages 20 --output jsonl
# Continue forward from a token returned by an earlier single-page request:
eve api get /freelance-jobs after='OPAQUE_CURSOR' limit=100 \
  --all-pages --max-pages 20
```

The CLI discovers supported envelopes from the operation's response schema: a
`cursor` object, exactly one record array, and a required string or integer `id`
on each record. Unsupported or ambiguous envelopes require single-page requests;
there is no endpoint allowlist or guessed record-field name.

Following [CCP's cursor contract](https://developers.eveonline.com/docs/services/esi/pagination/cursor-based/),
an initial scan follows `before` to older records. Supplying `after` selects a
forward scan; supplying both is rejected. Tokens are passed back unchanged as
URL-encoded query values. An empty record array ends the scan. Duplicate IDs keep
the first version during backward scans and the last version during forward
scans. Result ordering follows first appearance across fetched pages.

With `--all-pages`, the record array is extracted and aggregated. JSON emits one
array, JSONL emits records after a successful scan, and table/Markdown/`--jq`
receive that same array. Cursor metadata is omitted from exports. Ordinary
single-page requests preserve their original envelopes and cursor tokens; use
those requests when maintaining synchronization checkpoints.

`--max-pages` counts every request, including the empty terminal page. Reaching
the cap while a nonempty page still has a next cursor is a failure, not a
successful truncated export. Repeated cursors, missing cursors on nonempty pages,
malformed envelopes, invalid record IDs, cancellation during aggregation, and
later API failures emit no partial stdout and return pagination exit code 7.
First-request failures retain their usual exit codes. Byte limits are shared
with numbered pagination. Authentication, request filters, caching policy, and
the original trusted ESI host are retained on subsequent requests.

`--page` only applies to numbered routes; it cannot be combined with cursor
aggregation.

### Wallet and mail ID pagination

`--all-pages` supports character wallet transactions, corporation wallet-division
transactions, and character mail headers through both shortcuts and `eve api`:

```sh
eve character wallet transactions --all-pages --max-pages 20 --output jsonl
eve corporation wallets transactions corporation_id=YOUR_CORPORATION_ID division=1 \
  --all-pages --max-pages 20
eve character mail labels=1 --all-pages --max-pages 20
eve api call GetCharactersCharacterIdMail --all-pages --max-pages 20
# Resume at an explicit older boundary:
eve character wallet transactions from_id=YOUR_TRANSACTION_ID --all-pages
eve character mail last_mail_id=YOUR_MAIL_ID --all-pages
```

The registry requires a documented integer query cursor and an integer record ID:
`from_id` maps to `transaction_id`, and `last_mail_id` maps to `mail_id`. Other
shapes require single-page requests. IDs remain exact signed 64-bit integers;
automatic scans require positive cursor and record IDs. Although the mail schema
makes `mail_id` optional, every record must include it for automatic aggregation.

[CCP's from-ID contract](https://developers.eveonline.com/docs/services/esi/pagination/from-id/)
allows the wallet boundary record to be returned again. The CLI keeps each
transaction only once, retaining its first fetched version, and stops on a page
containing only that boundary record or on an empty array. It also accepts
responses that exclude the boundary. Mail's `last_mail_id` returns only IDs below
the boundary, as documented in the
[official specification](https://esi.evetech.net/meta/openapi.json?compatibility_date=2026-08-18);
mail scans stop on an empty array. A short page alone never ends either scan.
Each next cursor uses the smallest returned ID, without subtracting from it.

Exports are arrays in first-seen order, with one record per line for JSONL.
`--jq`, table, and Markdown receive the same aggregate. Single-page requests
remain unchanged. The selected character, authentication, filters such as mail
labels, and request headers are retained; corporation/division IDs must still
be supplied explicitly. No extra scopes are requested automatically.

`--max-pages` counts the terminal request, including a wallet boundary-only page.
The default 100-page and hard 1000-page caps, 64 MiB aggregate limit, and
no-partial-output policy apply. Invalid/missing IDs, non-advancing cursors,
out-of-boundary records, cancellation, or later request failures return exit code
7 without stdout; first-request failures retain their usual codes. `--page` is
not supported for these routes. Pagination retrieves only history currently
available from ESI, not a permanent archive.

## Filter and reshape JSON with jq

Use `--jq '<expression>'` to process JSON before formatting it. The embedded
[gojq](https://github.com/itchyny/gojq) engine supports familiar jq projections,
`select`, `map`, sorting, grouping, and arithmetic without installing `jq` or
launching a shell.

```sh
eve api call GetCharactersCharacterIdSkills \
  --jq '.skills | map(select(.trained_skill_level < 5) | {skill_id, trained_skill_level})' \
  --output md

eve agents recommend near=Nein jumps=10 \
  --jq '[.results[] | {agent: .agent.agent_name, level: .agent.level, jumps}]' \
  --output table

eve api get /markets/10000002/orders order_type=sell type_id=34 --all-pages \
  --jq 'map(.quantity) | add' --compact
```

The order for API responses is **fetch/aggregate pages → query → resolve table IDs
→ format**. Only surviving IDs are looked up. Preserve semantic names such as
`type_id` and `skill_id` in a projection if you want automatic name resolution;
renaming them to arbitrary labels removes that lookup hint. JSON/JSONL output
never performs table name enrichment.

For high-level `agents` commands, a query receives the full structured report
(including `.results`), after the command's filters/sorting/limit, rather than the
compact presentation rows. `agents show` exposes `.result`. A query overrides the
preset agent table columns, so project exactly the fields you want. Other JSON
commands, such as `api describe`, `version`, and `characters list`, also support
`--jq`.

One emitted query value keeps its shape; multiple emitted values are collected
into an array, and zero values produce `[]`. Use `[ ... ]` in the expression when
you want an array even for a single result. JSONL then writes array elements as
individual lines. This keeps `--output json` valid JSON rather than concatenated
JSON documents. Runtime query failures emit no partial query output. `--output
raw` cannot be combined with `--jq`.

Expressions are compiled before command execution and evaluated with a two-second
budget (`--jq-timeout` can override it), at most 10,000 emitted results, and at most
64 MiB of serialized result data. Integer IDs retain precision, including values
above 2^53. Queries do not have environment-variable access, module/file loaders,
additional input streams, shell execution, or network helpers. This is gojq query
syntax, not the complete standalone jq command-line interface.

## Friendly tables and ID names

Use `--output md` (or `--output markdown`) for a Markdown table with a header
separator row and padded columns aligned by Unicode display width, suitable for
README files and reports. The source text stays readable in a terminal or editor. It shares friendly headings,
row expansion, and ID resolution with `--output table`, which retains its aligned
terminal layout. Markdown punctuation, pipes, and HTML in API values are escaped.

```sh
eve api call GetCharactersCharacterIdSkills --output md > skills.md
```

API tables use readable column headings (`type_id` → `Type ID`, `total_sp` →
`Total SP`) and resolve recognized EVE references by default. A resolved cell
retains its original ID, for example `Tritanium (34)`. Strings are shown without
JSON quotes and terminal control characters are escaped. JSON, JSONL, and raw
output preserve the original API data and never trigger name lookups.

This implementation uses the official ESI API for lookups rather than requiring
a full static-data download. The public `/universe/names` endpoint batches IDs
(up to the limit documented in the loaded specification). Item groups and
categories, market groups, and dogma attributes/effects use their documented GET
endpoints. Race, bloodline, and ancestry names use the corresponding public
catalog endpoints. Lookup requests are
built through the same specification registry and HTTP client as normal calls,
with compatibility date, language, timeouts, and host restrictions. They never
carry bearer credentials, even when displaying a protected response.

Recognized references include item/ship/skill types, groups, categories, market
groups, dogma attributes/effects, races, bloodlines, ancestries,
characters, corporations, alliances, factions, stations, regions, constellations,
and solar systems. Standings `from_id` values use `from_type`: agents resolve as characters,
NPC corporations as corporations, and factions as factions, with the same cache
and TTL policies. Missing or unknown `from_type` values remain numeric.
Known owner/contact/party fields use the categories returned
by the public name endpoint. `location_type=item` is not looked up as a universe
location. Arbitrary `item_id`, `order_id`, `contract_id`, and other ambiguous IDs
are left numeric. Private structure names and player-assigned inventory item
names are not resolved: they require separate permissions and must not enter a
shared public-name cache. Unknown, inaccessible, expired, or failed lookups leave
the original numeric value in place with a short diagnostic on stderr; `--quiet`
suppresses that diagnostic. No ID is converted through floating point.

```sh
eve api get /markets/10000002/orders order_type=sell type_id=34 --output table
eve api call GetCharactersCharacterIdSkills --output table
# Numeric IDs only, with friendly headers:
eve api get /markets/10000002/orders order_type=sell --output table --resolve-ids=false
# Change the lifetime for names that may change:
eve api get /markets/10000002/orders order_type=sell --output table --name-cache-ttl 6h
# Refresh names shown in this table, including static names:
eve api get /markets/10000002/orders order_type=sell type_id=34 --output table --refresh-names
# Use cached names only (no additional lookup requests):
eve api get /markets/10000002/orders order_type=sell --output table --lookup-limit 0
```

Names persist under the OS cache directory, separated by compatibility date,
language, and identifier category. Static universe/type/group/category/dogma/catalog names
have no default expiry and remain until explicitly refreshed or cleared.
Character, corporation, and alliance names default to a **24-hour TTL**.
`--static-name-cache-ttl` can give static names a TTL as well. A TTL of `0` means
retain until explicit refresh for either class; negative durations are rejected.
TTL overrides also apply to entries already on disk. Unknown-ID results are
cached for 15 minutes rather than repeatedly querying missing entities.
Concurrent processes write individual entries through complete temporary files
and rename, so they do not replace a shared cache index or lose unrelated
updates. On Windows, transient sharing/access errors during replacement are
retried for up to two seconds. A failed replacement retains the previous entry
and removes its temporary file.

```sh
# Persist preferences:
eve config set name_cache_ttl 6h
eve config set static_name_cache_ttl 168h
eve config set resolve_ids false
# Maintain the public-name cache (never touches profiles or credentials):
eve cache names path
eve cache names refresh --lookup-limit 10000 --lookup-timeout 1m
eve cache names refresh --language de
eve cache names clear
```

Cache refresh updates names already cached for the selected compatibility date
and language; it does not download the entire universe. Newly encountered IDs
are fetched lazily when a table needs them. `--no-cache` bypasses both reads and
writes of the name cache for that request. `--refresh-names` replaces successful
lookups in the cache; a temporary failure does not overwrite an existing name.
Expired names are not presented as current when a refresh fails.

Lookups are bounded to 1,000 uncached IDs by default (`--lookup-limit`, maximum
10,000), 32 lookup calls, and ten seconds total (`--lookup-timeout`). At most
10,000 distinct references are collected for a table; further references remain
numeric. Public bulk lookups that reject a batch are split within that same
budget so one invalid ID does not hide every valid name. Pagination collects the
response before resolving names, deduplicating IDs across pages. Cache refresh
returns a nonzero exit code if it cannot resolve/save all selected entries;
normal table enrichment is best effort and does not turn a successful primary
API call into a failure. Ctrl-C still cancels the command.

## Specification and compatibility policy

Official references:

- [ESI overview](https://developers.eveonline.com/docs/services/esi/overview/)
- [API explorer](https://developers.eveonline.com/api-explorer)
- [OpenAPI migration](https://developers.eveonline.com/blog/changing-specs-from-swagger-to-openapi)
- [Compatibility-date versioning](https://developers.eveonline.com/blog/changing-versions-v42-was-getting-out-of-hand)

The bundled OpenAPI contract uses unversioned routes with a compatibility date. Runtime requests do not use moving `/latest/` aliases. The reviewed date is
**2026-08-18**, the effective version returned by the official service when queried
for 2026-10-27. The snapshot contains **233 operations across 218 paths**, including
protected operations. Its source is:

```text
https://esi.evetech.net/meta/openapi.json?compatibility_date=2026-08-18
```

`internal/spec/openapi.json` is the unmodified official OpenAPI 3.1 snapshot.
`make spec-update` reproduces the bundled download and checks its effective
version. Review schema changes and tests before committing an updated snapshot.
The downloaded snapshot retains CCP's license and contact metadata.

```sh
# Explicitly refresh a local cached specification for the selected date:
eve api spec update
# Inspect the cached spec on subsequent commands (no network at startup):
eve api list
# Override compatibility behavior explicitly:
eve api get /status --compatibility-date 2026-08-18
```

Local updates are validated before being installed atomically beside the config
file. They never modify the bundled snapshot or automatically advance the date.
The configured date selects the cached snapshot at startup; otherwise the bundled
snapshot is used. A one-command `--compatibility-date` override changes the request
header but does not switch the loaded registry. To change the persistent registry,
set the date in configuration, then run `api spec update`. Inspect changed schemas
before using a newer date.

## Configuration

```sh
eve config path
eve config show
eve config set user_agent 'my-eve-cli/0.1 (+https://example.com/contact)'
eve config set compatibility_date 2026-08-18
```

Configuration lives under the OS user config directory (`eve/config.json`), uses
atomic writes, and has mode 0600 on Unix. It contains no tokens or client secrets. Profile metadata and, with explicit file
fallback, separate credential files live in the same directory.
Windows permissions inherit directory ACLs. `--timeout` defaults to 30 seconds per
HTTP attempt, `--no-cache` bypasses the process-local cache, `--verbose` names the
operation on stderr, and `--quiet` suppresses progress diagnostics. The snapshot
supports only `tranquility`; unsupported datasource values are rejected.

The public HTTP client honors ETags, Last-Modified, Expires, Cache-Control,
conditional 304 responses, and representation headers. Cache contents last only
for the process; there is no persistent response cache. The public ID/name cache
described above is persisted separately. Private responses are excluded. GET retries
are bounded to three attempts for 420/429/5xx, honor Retry-After, and otherwise use
jittered exponential backoff. Delays beyond 60 seconds return retry guidance.
Transport failures are returned directly. Redirects are refused, and dispatch is
restricted to `https://esi.evetech.net`. Cancellation propagates through requests
and backoff. Persistent HTTP cache storage remains future work.

### Rate-limit cooldowns

Each shared ESI client permits at most four network requests in flight, including
retries. Pagination and name lookups using that client share its cooldown state.
Fresh cache hits need no network slot and remain available during a cooldown.

The client follows CCP's [bucket rate-limit contract](https://developers.eveonline.com/docs/services/esi/rate-limiting/)
and [global error-limit headers](https://developers.eveonline.com/docs/services/esi/best-practices/):

- The official specification's `x-rate-limit.group` groups related routes before
  their first request; `api describe` includes the complete rate-limit extension.
  Response `X-Ratelimit-Group` headers can update the route's group. Without
  either source, the fallback groups pages of the same method/path.
- A `429` with `Retry-After` pauses that bucket. Authenticated buckets use the
  verified application/character identity, so another character has its own
  bucket and access-token rotation keeps the cooldown. Credentials supplied
  directly to the internal HTTP client use an opaque credential digest instead.
- A response reporting `X-Ratelimit-Remaining: 0` and a valid
  `X-Ratelimit-Limit` pauses its bucket for the advertised window. This is a
  conservative fallback because successful responses supply no exact token
  return time; a `429`'s explicit `Retry-After` is more precise.
- `X-ESI-Error-Limit-Remain: 0` pauses all network requests on that client until
  `X-ESI-Error-Limit-Reset`. A `420` also honors the reset and `Retry-After`, using
  the longer delay when both are present. No historical error quota is assumed.

Cooldowns apply before reads and writes; writes remain single-attempt. A delayed
concurrent response cannot shorten an active cooldown. Waiting requests release
network slots so unrelated buckets can continue. Cancellation interrupts both
cooldowns and the concurrency queue. Each attempt waits at most 60 seconds for
cooldowns; longer or repeatedly extended pauses return retry guidance instead.
A request prevented by a cooldown exits with code 6, or code 7 if pagination has
already begun, with no partial aggregate written to stdout.

State lasts only for that client within the command. Separate CLI processes do
not coordinate, and the client does not forecast a full floating-window token
balance. `--no-cache` bypasses caching while retaining these rate protections.

### HTTP cache revalidation

Public GET responses may be reused within a command while they remain fresh.
Freshness follows [HTTP caching rules](https://www.rfc-editor.org/rfc/rfc9111.html):
`max-age` takes precedence over `Expires`, and `Date`, `Age`, request delay, and
time spent in the local cache reduce the remaining lifetime. Malformed or
duplicate lifetime values require revalidation. No freshness lifetime is guessed
when the server supplies none.

Stale entries use `If-None-Match` when an ETag is available, falling back to
`If-Modified-Since` for a valid Last-Modified date. A successful `304` retains the
body and refreshes response metadata and expiry, including pagination headers.
An unsolicited `304`, or one with a mismatched validator, is rejected. Cached
response copies cannot mutate the stored body/headers, and a delayed validation
cannot overwrite an entry updated by another request.

Cache keys normalize query-key order while preserving repeated-value order and
partition by request headers, including compatibility date and language. Request
cache directives affect reuse rather than representation selection; responses
that explicitly vary on `Cache-Control` or `Pragma` are conservatively not stored.
Other `Vary` fields remain isolated by the complete request-header key.

Response `no-cache` requires validation before reuse. Response `no-store`,
`private`, `Set-Cookie`, `Vary: *`, and partial responses are not stored. A
successful replacement or validation that changes to an uncacheable policy
evicts the older entry. Requests with credentials, cookies, ranges, or explicit
conditions bypass the internal cache. Caller-supplied conditions are preserved;
a resulting `304` cannot be reconstructed without an internal validation.

`--no-cache` bypasses cache reads and writes without modifying earlier entries.
Explicit request `Cache-Control: no-store` behaves the same way. Request
`no-cache`, `max-age`, `min-fresh`, and legacy `Pragma: no-cache` can require a new
request even for a locally fresh entry. The cache never serves stale data after
a transport/API failure. These policies reduce redundant requests within a
process; they do not provide cross-command storage.

## EVE SSO and character profiles

Normal login uses the bundled public client ID and
[CCP's native PKCE flow](https://developers.eveonline.com/docs/services/sso/),
without a client secret. The default callback is:

```text
http://127.0.0.1:42832/callback
```

Log in with the scopes your commands need:

```sh
eve auth scopes
eve auth login --scopes esi-skills.read_skills.v1,esi-skills.read_skillqueue.v1
# Equivalent repeated positional scope arguments:
eve auth login scope=esi-skills.read_skills.v1 scope=esi-skills.read_skillqueue.v1
```

Client ID precedence is `EVE_CLIENT_ID`, then a nonempty configured `client_id`,
then the bundled default. Defaults work without a configuration file. To use your
own application, register it at [EVE Developers](https://developers.eveonline.com/),
enable the required scopes, register the matching loopback callback, and set:

```sh
eve config set client_id your-application-id
eve config set redirect_uri http://127.0.0.1:42832/callback
```

Changing the client ID requires reauthorization for existing character profiles;
the CLI never silently transfers tokens between application identities.

Login opens the system browser and listens only on the registered loopback
address. Authorization instructions go to stderr; stdout contains the verified
character's ID, name, granted scopes, and expiry as JSON. State and PKCE are fresh
for each attempt. Authorization codes, access tokens, and refresh tokens are never
printed. The login timeout defaults to five minutes (`--login-timeout`); Ctrl-C
cancels it and releases the listener.

Use `--no-browser` to open the printed authorization URL yourself. If a loopback
listener is unavailable, restart with `--manual --no-browser`, authorize, and paste
the complete callback URL into stdin. The browser may show a connection error in
manual mode because no listener is running; copy its final address. The CLI checks
the registered redirect, state, and code before exchange. Both modes require a
registered HTTP callback using `127.0.0.1` or `[::1]` with an explicit nonzero port;
custom URL schemes and `localhost` callbacks are not supported. Treat the callback
URL as a temporary secret and do not save or share it.

Request all scopes explicitly with:

```sh
eve auth login --all-scopes
```

This requests every OAuth scope in the loaded ESI specification, including write
scopes. For a custom developer application, enable those scopes first; the CLI cannot
bypass CCP's application scope restrictions. It does not include scopes absent
from the loaded specification. `--all-scopes` cannot be combined with `--scopes`
or positional `scope=...` arguments. It applies to this authorization only, so
additional scopes introduced by later spec updates require another login.

Login with no scopes requests identity only. Scope grants cannot be silently
expanded: rerun login with the complete desired scope set to reauthorize that
character. `api describe` shows the exact scopes for each operation. JWT signature
verification uses discovered RSA JWKS keys and permits only RS256; expiry, issuer,
character identity, and both the application and `EVE Online` audiences are checked
before saving a profile. OAuth/JWKS requests use the official SSO HTTPS host and
refuse redirects.

```sh
eve auth status
eve characters list
eve characters use 12345678
eve characters use 'Your Pilot Name'
eve api call GetCharactersCharacterIdSkills
# Log in again to add another character without changing the active selection:
eve auth login --scopes esi-skills.read_skills.v1
eve api call GetCharactersCharacterIdSkills --character 23456789
eve auth refresh --character 12345678
eve auth logout --character 23456789
eve characters remove 12345678
eve auth logout --all
```

The first profile becomes active. Subsequent logins do not switch an existing
selection. Removing the active profile clears the selection; use `characters use`
to choose another. `--character` takes precedence over `EVE_CHARACTER_ID`, which
takes precedence over the active default. Unknown selections fail instead of
falling back. Profiles are bound to their client ID; changing the developer client
ID requires reauthorization. Scope checks happen before protected requests. Public
requests remain unauthenticated even when profiles exist. Request previews load
only profile metadata and never retrieve or display bearer credentials.

Access tokens expiring within a minute refresh automatically. Refresh validates
the new identity, persists any rotated refresh token, and serializes across CLI
processes and goroutines. Revoked refresh grants mark the profile as requiring
reauthorization and are not repeatedly retried. `auth status` is an offline view of
saved expiry and authorization state, not a live check of CCP consent.

### Credential storage

The default `credential_store=keyring` uses macOS Keychain, Windows Credential
Manager, or Linux Secret Service. On Linux, a running, unlocked Secret Service and
D-Bus session are required. A store failure never silently falls back to disk.
For an environment without a supported credential store, explicitly opt in before
login:

```sh
eve config set credential_store file
eve auth login --scopes esi-skills.read_skills.v1
```

The file backend stores plaintext credentials in individual
`credentials-<character-id>.json` files beside `profiles.json`. On Unix the profile
directory must have mode 0700 and files mode 0600; insecure files and symlinks are
rejected. Writes use synced temporary files and rename. On Windows, Go permission
bits do not enforce access restrictions: secure the profile directory with a user
only ACL, or retain the default OS credential store. Protect backups as well.
`config show`, `auth status`, and `characters list` never include token contents.

Log out all profiles before changing storage backends; automatic credential
migration is not provided. Logout/removal deletes local tokens and metadata. It
does not revoke consent at CCP or erase tokens from backups; revoke the
application in EVE's authorized applications page when remote revocation is needed.
The store uses an `.auth-lock` directory. After an abnormal process termination,
confirm no `eve` process is running before removing a stale lock beside the config
file. Normal completion and cancellation release it automatically.

Current limitations include unsupported regex/custom-schema dialects,
persistent authenticated caching, rate coordination across CLI processes, and
release signing/attestations. Native packaging is covered in the
[release guide](releasing.md#native-release-packages). ESI only supports the actions present in the official
specification; the CLI cannot edit skill queues or fly ships through invented API
operations.

## NPC agent discovery

`eve agents` joins a compact local directory built from CCP's official Static Data
Export with the selected character's ESI standings and active social skills. It
never infers mission counts, completion dates, or mission types from personal
standings. The generic `eve api` commands remain available.

### Initial setup and updates

```sh
./bin/eve agents update
# A slow connection may need a longer per-request timeout:
./bin/eve agents update --timeout 2m
# Rebuild the same build after an importer/rules change:
./bin/eve agents update --force
```

Setup is explicit; browsing agents never silently downloads a large archive.
The updater reads CCP's
[official build manifest](https://developers.eveonline.com/static-data/tranquility/latest.jsonl)
and downloads that build's JSONL ZIP, following the
[official automation contract](https://developers.eveonline.com/docs/services/static-data/).
The archive is currently about 95 MiB, capped at 256 MiB, and deleted after
processing. Progress and the reported download size go to stderr. An unchanged
build/index/rules version skips the archive download. `--update-timeout` bounds
the whole update (default five minutes); `--timeout` bounds each HTTP request.

The importer streams only the relevant ZIP members: `npcCharacters`,
`agentTypes`, `npcCorporationDivisions`, `npcCorporations`, `factions`,
`mapSolarSystems`, `npcStations`, `stationOperations`, `agentsInSpace`,
`mapStargates`, `epicArcs`, `types`, and `_sde`. Skill IDs are identified from the SDE's English
skill names, not a separate manually maintained ID list. Station names follow
[CCP's naming rules](https://developers.eveonline.com/docs/guides/staticdata/).
English names are used for the directory. The tested official build 3654997
contains 10,966 agent records, including 8,775 ordinary agents, and a routing
graph of 8,490 solar systems with 13,978 directed stargate links.

The compact gzip index lives at `<OS cache directory>/eve/agents/index.json.gz`.
Agents are sorted by ID for binary search; queries scan the small directory in
memory rather than querying ESI per agent. Index format 2 also stores system names
and stargate adjacency. If you have the previous index, run `eve agents update`
once to rebuild it; the outdated cache error provides that instruction. The index records its format version,
SDE build, release/update timestamps, official source URL, rules version, and
archive SHA-256. The hash records the downloaded artifact's identity; it is not
a separately published CCP signature. HTTPS, ZIP CRCs for consumed members,
required datasets, build matching, joins, and index validation guard installation.
The new index is built in temporary files, synced, and renamed into place only
after success. Failed updates retain the prior index. Concurrent updates are
serialized with `.update-lock`; after a crash, confirm no update is running
before removing a stale lock in the same directory.

### Authentication and queries

```sh
eve auth login --scopes esi-characters.read_standings.v1,esi-skills.read_skills.v1
eve characters use 'Your Pilot Name'
eve agents --output table
eve agents level=3 division=security near=Lustrevik jumps=10 --output md
eve agents corporation="Caldari Navy" faction="Caldari State"
eve agents system="Jita" available=false
eve agents known --output table
eve agents show 3010811 --output md
eve agents recommend division=security near=Nein jumps=10 --clone-state omega --output table
eve agents level=3 division=security available=false sort=standing-gap limit=20
eve agents progression division=security near=Lustrevik jumps=10 --clone-state omega --output table
```

Selection follows the usual `--character`, `EVE_CHARACTER_ID`, and active-profile
precedence. The command validates scopes from the loaded ESI specification,
refreshes credentials through the existing profile manager, and makes two
protected requests: standings and skills. A third request for character location
is optional, and made only when an explicit origin was not supplied and the
location scope is already granted. No private standings/skills/location are written
to the SDE index or shared name cache. `--no-cache` and the existing HTTP request
rules apply. Removed agents with personal standings remain visible in `known`,
with indeterminate metadata; their names may be filled by the bounded public
name resolver without sending bearer credentials.

Default queries show only definitely available ordinary agents, sorted by name,
with `limit=50`. `available=false` **includes** unavailable and indeterminate
agents; `known` defaults to that inclusive mode. Filters combine with AND:
`level`, `division` (`research` also matches `R&D`), `corporation`, `faction`,
`system`, `security_min/max`, and `standing_min/max`. Corporation/faction/system
accept an exact name (case-insensitive) or numeric ID. Security filters use raw
system security, not rounded display values. Standing filters use the guaranteed
effective standing lower bound. `limit=1..10000` and `offset=0..100000` paginate
local results. Supported sorts are `name`, `level`, `-level`, `standing`,
`-standing`, `security`, `-security`, `jumps`, `standing-gap`, and `recommend`.

### Proximity, recommendations, and progression

`near=<system name or ID>` selects an exact, case-insensitive system from the
SDE, including systems with no agents. `jumps=0..1000` is an inclusive maximum
**stargate hop count**, not a straight-line radius. The origin is zero jumps away.
The CLI builds one breadth-first distance map per query from the persisted SDE
stargate adjacency; all agent distances then use that map. No route API calls or
per-agent lookups are needed. Isolated/unreachable systems and missing destination
metadata have null `jumps` and distinct `route_status` values; they never count
as zero jumps. Radius filters exclude destinations without a known route.

If `near` is omitted, the selected character's current system is used only if the
already-granted scopes include `esi-location.read_location.v1`. You can authorize
it together with the required standings/skills scopes:

```sh
eve auth login --scopes esi-characters.read_standings.v1,esi-skills.read_skills.v1,esi-location.read_location.v1
```

A missing location scope or an optional location failure leaves proximity unknown;
recommendations explain that fallback on stderr, and structured output records
it under `proximity`. `near=current` explicitly requires a usable character
location. A `jumps` filter or `sort=jumps` without an explicit system also requires
that origin, so it fails actionably instead of silently returning fabricated
distances. `near=none` disables the location request and proximity ranking. An
explicit `near=<system>` skips the location request entirely. Character location
is never saved into the public SDE or name cache.

Routes use the static graph's shortest directed stargate path, without safety or
avoidance weights. They can cross low/null security and do not include wormholes,
Ansiblex, jump drives, live gate closures, or temporary connections. Destination
security preferences do not make the route safe. Update the SDE when topology
changes. The tested official build has a six-stargate-hop path from Nein to
Lustrevik.

Recommendations use this deterministic lexicographic policy:

1. Accessible agents before known-unavailable agents, then indeterminate agents.
2. Higher mission level.
3. Fewer stargate jumps; unknown/unreachable distances follow known distances.
4. Existing positive effective corporation standing, then the closest usable
   Level 3/4 corporation progression goal, then corporation standing capped at 5
   for ranking. This avoids letting already-maxed standings dominate progression.
5. A late security preference: high-sec destinations first, then lower true
   security within high-sec (threshold 0.45). Lower-security high-sec is considered
   for potential mission rewards, not assigned a profit estimate. Other security
   classes do not displace access, mission level, proximity, or corporation ties.
6. Guaranteed effective standing, agent name, and agent ID as final tie-breakers.

The default recommendation limit is ten. JSON includes the factual ranking
explanation and corporation progression data for each result. There is no LP-store
valuation, market-price estimate, mission count prediction, or assertion that a
corporation is more profitable. `sort=security`/`-security` remain available when
raw security itself is the desired ordering.

`sort=standing-gap` is designed for unavailable-agent discovery: known locked
ordinary agents with exact positive/strict gaps come first, then bounded gaps,
then accessible agents, other known restrictions, and finally unknown eligibility.
Within a class it sorts by the total effective-standing gap (nonexclusive before
strictly-exclusive ties), proximity, name, and ID. This preserves the existing
meaning of `available=false` (inclusive) while avoiding pages of already-accessible
zero-gap agents ahead of locked targets. Indeterminate/special agents with
inapplicable gaps are never treated as zero-cost unlocks.

`eve agents progression` defaults to unavailable/indeterminate ordinary Level 3/4
targets, `sort=standing-gap`, and `limit=20`. Each result includes up to three
accessible agents in the same corporation, a separate corporation-only standing
gap when that path is viable, and the closest Level 3/4 corporation goals.
Corporation goals and helpers honor division, security, affiliation, and proximity
filters, and exclude destinations known to lack a static stargate route; level/standing filters select displayed targets rather than hiding useful
training agents. `show` and `known` use the full directory to build these paths,
not only agents with recorded personal standings.

Regular missions with other agents can build **corporation** standings. They do
not directly build the locked target agent's personal standing or faction
standing. Faction gains require separate storyline or other faction-reward
mechanisms. A corporation-only progression path is not offered when a personal
or faction blocker must first be repaired; the advice explains those conditions.
If faction or personal standing already qualifies, the corporation route only
needs to clear its own -2 block, rather than unnecessarily reaching the level
threshold. `corporation_target_effective` and `corporation_gap_exclusive` record
that distinction, including a strict positive improvement from exactly -2.
Active Connections/Diplomacy/Criminal Connections modifiers remain part of every
calculation. Omega, special-agent requirements, and missing data are not erased
by reaching a standing target.

### Eligibility and uncertainty

The evaluator follows
[CCP's standings rules](https://support.eveonline.com/hc/en-us/articles/203217152-Standings):
ordinary Level 1 agents do not require standings; Levels 2–5 require 1, 3, 5,
and 7 respectively. Any applicable faction, corporation, or personal agent
standing can qualify, provided none is at or below **-2 effective standing**.
Level 1 uses `required_standing=-10` in JSON to match CCP's table, but bypasses
standing blocks. Gap calculations use unrounded effective standings and minimize
the total improvement across all applicable sources: **clear every -2 blocker
and make at least one faction/corporation/personal standing meet the threshold**.
For example, a qualifying faction standing plus corporation -3 and agent -4
needs strictly more than 3 total effective points (more than 1 corp point and more
than 2 personal points), not merely the first block's gap. A strict boundary is
represented by `standing_gap_exclusive=true`; the numeric gap is an infimum.

`standing_gap`, `minimum_standing_gap`, `standing_gap_status`,
`standing_gap_source`, `qualifying_source`, and `standing_changes` expose the
plan and its uncertainty. The gap is an aggregate of effective-standing points,
not raw-standing gain, skill levels, missions, or time. Bounds distinguish a
possible minimum from the conservative plan where modifiers are uncertain.
An exact minimum plan may target a personal or faction standing; the separate
`corporation_only_gap` identifies when ordinary missions with other agents offer
a practical alternative. Changes in social skills can affect several sources
simultaneously; no mission/skill training schedule is inferred.

For negative raw standings, Diplomacy adds `(10 - raw) * 0.04 * active_level`.
For positive raw standings, Connections applies to reviewed non-pirate factions;
Criminal Connections applies to reviewed pirate factions. They are alternatives,
not stacked bonuses. Connections V changes raw 1.0 to effective 2.8. The active
skill level is used, not the trained level of an inactive skill. ESI can return a
stale skill snapshot; the CLI does not extrapolate unreported training completions.

The SDE does not export CONCORD's faction standings. The reviewed classification
covers the four main empires, Ammatar and Khanid as non-pirate, and Guristas,
Angel Cartel, Blood Raiders, Sansha and Serpentis as pirate. Other factions are
not guessed: the evaluator calculates bounds using both possible modifier skills.
It still returns a definite result when both possibilities agree on eligibility.

A missing standing is a missing relationship: raw/effective values are null, with
a neutral threshold baseline and **no skill bonus**. A recorded zero remains a
recorded zero. CCP describes bonuses for positive standings, while other game
references describe bonuses on recorded zero too. The evaluator exposes the
possible range `[0, applicable bonus]`; if the distinction affects access, it
returns `available=null` and `status=indeterminate` instead of asserting access.
JSON retains full-precision raw values, exact effective values when established,
modifier names, bounds, the standing source, gaps, and an explanation.

Storyline, career, event/COSMOS, epic-arc, factional-warfare, research, tutorial,
CONCORD, heraldry, agents in space, and unknown future agent types are explicitly
excluded from ordinary-agent availability. They remain inspectable with
`available=false`, `known`, or `show`, with `available=null`: invitations,
mission/arc progress, enrollment, research qualifications and slots, and similar
conditions are not fully exposed by these two ESI endpoints. Research field skill
IDs are retained where present, but are not treated as sufficient to qualify.

[Alpha clones can accept missions only through Level 3](https://support.eveonline.com/hc/en-us/articles/213020969-Alpha-and-Omega-Clone).
ESI does not expose current subscription state, so Level 4–5 results that otherwise
qualify remain indeterminate by default. Supply `--clone-state omega` or
`--clone-state alpha` only to declare the actual account state; this assertion is
recorded in JSON and is never silently inferred from skill levels. Current docking,
travel safety, mission availability, and other server-side conditions are not
promised by a standings-based evaluation.

Tables/Markdown use compact ordered columns: Agent, Level, Division, Corporation,
System, Jumps, Security, Standing, Available. `sort=standing-gap` and `progression`
add Gap, Source, and Progression columns. An uncertain standing is labeled as a lower
bound. JSON returns a report with numeric IDs, source provenance, clone-state
assumption, active social skills, total matches, pagination, and structured
results. JSONL emits one result per line with character/build/rules/clone context.
`show` includes raw/effective standings, requirements, status/reason, gaps, and
source-data details, route context, multi-source changes, and corporation paths.
JSON and calculations are not rounded for presentation.

For an opt-in conformance check against a downloaded public archive:

```sh
EVE_TEST_SDE_ARCHIVE=/path/to/eve-online-static-data-3654997-jsonl.zip \
EVE_TEST_SDE_BUILD=3654997 go test ./internal/agents -run TestOfficialSDEOptIn -v
```

## Troubleshooting

- Unknown operation: run `eve api list filter=...`; old Swagger operation IDs and
  `/latest/` aliases are not used by this registry.
- Missing/ambiguous parameters: run `eve api describe <operation-ID>` and use
  explicit namespaces or the method-specific command.
- Missing credentials: run `eve auth login` with the
  operation's scopes, and choose a profile with `eve characters use`.
- Missing scopes: reauthorize with the complete required scope set; no automatic
  scope expansion takes place.
- OS credential store unavailable: unlock/start the platform store, or explicitly
  choose the file backend before login. The CLI never silently downgrades storage.
- A non-JSON success response: choose `--output raw`.
- Too many pages: use a narrower query or explicitly raise `--max-pages` within
  its bound. No incomplete aggregate is emitted.
- Invalid cached spec/config: inspect the files beside `eve config path`; remove
  an invalid local spec file to fall back to the bundled snapshot.
- Rate limiting: honor returned retry guidance; the CLI does not retry writes or
  wait indefinitely.
