# AGENTS.md — EVE Online CLI

## Mission

Build a production-quality, cross-platform command-line utility in **Go** for interacting with CCP Games' official **EVE Swagger Interface (ESI)** API. The working binary name is `eve` (make this configurable if a naming conflict arises).

The CLI must support EVE SSO login, multiple characters, automatic token refresh, broad ESI endpoint coverage, and flexible `param=value` arguments. It should work equally well for humans exploring ESI and for scripts consuming structured output.

**Primary design principle:** derive API operations, parameters, schemas, and scope requirements from the official machine-readable ESI specification instead of hand-writing a separate command for every endpoint. Provide ergonomic shortcuts for frequently used operations, backed by the same API client.

## Authoritative references

- ESI overview: https://developers.eveonline.com/docs/services/esi/overview/
- ESI API explorer: https://esi.evetech.net/ui/
- ESI OpenAPI/Swagger specification: discover the current supported specification from the official ESI service; verify its format and endpoints rather than assuming a permanent URL or version.
- SSO documentation: https://developers.eveonline.com/docs/services/sso/
- SSO OAuth metadata: https://login.eveonline.com/.well-known/oauth-authorization-server
- EVE developer application registration: https://developers.eveonline.com/

Official documentation and the current machine-readable specification take precedence over this file when API details change. Do not invent ESI endpoints, required scopes, response fields, or game actions. ESI cannot perform every action available in the game client.

## Technology and dependencies

- Language: Go; use a current stable Go release, with the version pinned in `go.mod` and CI.
- CLI: `github.com/spf13/cobra` (prefer Cobra's native flags and help conventions).
- Configuration: standard library plus a small explicit config loader; avoid heavyweight frameworks unless justified.
- HTTP: `net/http` with reusable transports, contexts, timeouts, and safe connection pooling.
- OAuth2: `golang.org/x/oauth2` where applicable, with `crypto/rand` and SHA-256 PKCE.
- Secure credential storage: prefer OS credential stores (macOS Keychain, Windows Credential Manager, Linux Secret Service); allow a clearly documented restricted-permissions file fallback.
- JSON: `encoding/json`; preserve large integer IDs and avoid lossy floating-point conversions.
- Testing: standard `testing`, `httptest`, fuzz tests where useful, and optionally `testify`.
- Choose dependencies for maintenance, portability, and testability. Do not add a framework solely to avoid a small amount of idiomatic Go.

## CLI user experience

### Command structure

Implement the following command families:

```text
eve auth login [scope=...] [--scopes ...]
eve auth logout [--character ...] [--all]
eve auth status
eve auth refresh [--character ...]
eve auth scopes
eve characters list
eve characters use <character-name-or-id>
eve characters remove <character-name-or-id>
eve api list [filter=...]
eve api describe <operation-or-path>
eve api call <operation-or-method-path> [param=value ...]
eve api get <versioned-path> [param=value ...]
eve api post <versioned-path> [param=value ...]
eve api put <versioned-path> [param=value ...]
eve api delete <versioned-path> [param=value ...]
eve config show
eve config set <key> <value>
eve config path
eve version
```

The `api` family is the guaranteed universal interface. Add generated/discovered aliases such as `eve character skills`, `eve character skillqueue`, `eve character wallet`, `eve character assets`, `eve corporation ...`, `eve market ...`, and `eve universe ...` when they can be mapped unambiguously to real operations. Never let aliases drift from the underlying specification.

### `param=value` semantics

Support repeated positional `key=value` arguments after an API command, as well as standard flags for global options. Parse each argument by splitting on the **first** `=` only, so values can contain `=`. Preserve the order of repeated keys.

Examples (illustrative; resolve actual operation names and required fields from the current specification):

```bash
eve auth login --scopes esi-skills.read_skills.v1,esi-skills.read_skillqueue.v1
eve characters list
eve api list filter=skills
eve api describe get_characters_character_id_skills
eve api call get_characters_character_id_skills character_id=12345678
eve api get /characters/12345678/skills/ --output json
eve api get /markets/10000002/orders/ order_type=sell type_id=34 page=1
eve api post /universe/names/ --body '[34,35,36]'
eve api get /characters/12345678/assets/ page=2 --character 12345678
eve character skills --character 12345678 --output table
```

Parameter handling rules:

1. Resolve the operation against the current specification and classify arguments into **path**, **query**, **header**, and **request body** parameters.
2. Accept explicit namespaces such as `path.character_id=...`, `query.page=...`, `header.X-Foo=...`, and `body.field=...` to resolve ambiguities. Unqualified keys are allowed only when unambiguous.
3. Validate required parameters, enums, primitive types, arrays, and request body shapes against the specification when available. Report clear errors with `eve api describe` guidance.
4. Support repeated keys for arrays and repeated query parameters where permitted; support comma-separated values only when the schema or documented CLI syntax makes the interpretation unambiguous.
5. Support `--body <JSON>`, `--body-file <path>`, and `--body-file -` for stdin. For structured JSON bodies, permit `body.foo=...` and nested dotted paths only when safely and unambiguously representable. Do not silently coerce arbitrary strings into JSON.
6. Support `--header key=value` for explicit headers, but never allow accidental replacement or disclosure of managed Authorization headers.
7. Percent-encode query values and path segments correctly. Never construct URLs by concatenating untrusted strings without parsing and validation.
8. Auto-fill a character ID from the selected profile **only** when the operation's documented path parameter denotes that authenticated character and the substitution is appropriate. Do not silently substitute corporation or other IDs.
9. Make help, error messages, and shell completion discover available parameters and their types.
10. Keep `--` semantics compatible with normal CLI conventions.

### Output and automation

- Default to pretty-printed JSON for API responses; support `--output json|jsonl|table|yaml|raw` (YAML can be implemented after the core formats).
- `--output json` must emit valid JSON to stdout with no banners, progress messages, or diagnostics mixed in. Add `--compact` for one-line JSON.
- Provide `--jq` only if a suitable dependency or safe embedded query implementation is deliberately selected; otherwise prefer an external `jq` pipeline.
- Support `--page N`, `--all-pages`, and `--max-pages N` for paginated endpoints, respecting documented pagination and response headers. Bound potentially huge downloads.
- When aggregating pages, return a consistent JSON array for array endpoints, or JSONL when requested. Do not silently flatten incompatible response shapes.
- Send diagnostics, warnings, progress, and authentication instructions to stderr.
- Provide stable, documented exit codes for usage errors, missing credentials, missing scopes, transport errors, API errors, and partial pagination failures.
- Support `--quiet`, `--verbose`, `--timeout`, `--no-cache`, `--character`, and `--datasource` where meaningful.
- Never assume that an HTTP success response has a JSON body; support empty responses and other documented content types.

## EVE SSO and identity

Implement OAuth 2.0 **Authorization Code with PKCE (S256)** for an installed/native CLI application, using the current EVE SSO metadata and developer documentation. Do not use an embedded browser, resource-owner-password grant, or a client secret compiled into the binary.

1. Register an EVE developer application with an appropriate callback URI and approved scopes; document the setup in README. Obtain the client ID through configuration or environment variables.
2. Generate a cryptographically secure PKCE verifier/challenge and OAuth `state` for each login.
3. Launch the system browser, listen on a loopback callback when the registered redirect URI permits it, validate the state, exchange the authorization code, and stop the callback server. Provide a manual copy/paste callback fallback if browser or loopback handling fails and the registered redirect supports it.
4. Use the OAuth metadata document to discover endpoints. Validate returned JWTs according to CCP's current issuer, audience, signature/JWKS, expiry, and claim requirements. Do not trust unverified token claims.
5. Store tokens **per character** along with character ID, character name, granted scopes, and expiry. Support multiple characters, including multiple characters from the same account, without overwriting tokens.
6. Refresh expiring access tokens automatically with concurrency protection; persist rotated refresh tokens atomically. If a refresh token is revoked, require reauthorization rather than looping indefinitely.
7. Support explicit character selection, an active default character, and optional `EVE_CHARACTER_ID` environment selection.
8. Allow public ESI requests without authentication.
9. Request only configured/necessary scopes, make missing scopes actionable, and provide a way to reauthorize with additional scopes. Do not promise that scopes can be silently elevated.
10. Never print tokens, client secrets, authorization codes, or credential-store contents in logs, errors, telemetry, or config output. Mask secrets in verbose mode.
11. Use restrictive permissions for any fallback credential file (0600 on Unix-like systems), avoid symlink attacks where feasible, and write atomically. Document Windows equivalents.
12. Authentication must be testable without contacting the real SSO service.

## ESI API coverage and compatibility

- Build a generic OpenAPI/Swagger-driven operation registry, including HTTP method, versioned path, operation ID, summary, parameter definitions, request schema, response schema, security scopes, and pagination information.
- Fetch or generate the registry from CCP's official specification. If generating at build time, commit a reproducible snapshot and a documented update command. Prefer shipping a bundled snapshot for offline help and startup, with explicit `eve api spec update` for refreshing it.
- Preserve **explicit versioned ESI routes**; do not depend on moving `latest` aliases for runtime requests. When resolving a logical operation, select its version using a documented, reproducible policy.
- Include `X-Compatibility-Date` on ESI requests. Pin a reviewed date in code/configuration and provide an override (`--compatibility-date`); do not automatically advance it without testing compatibility. Validate `YYYY-MM-DD`.
- Discover which endpoints are public, which need scopes, and which accept writes. A user's SSO consent does not imply that all ESI operations are available.
- Support `GET`, `POST`, `PUT`, and `DELETE` where present in the specification, including request bodies and empty responses.
- Expose as much of the official API as practical: characters, skills, skill queues, corporations, alliances, assets, inventory, locations, universe, markets, contracts, industry, wallet, mail, contacts, standings, fittings, fleets, killmails, sovereignty, routes, and other currently supported categories.
- Do not implement a hand-curated allowlist that excludes newly added endpoints. Unrecognized endpoints may be accessed through an explicitly opt-in raw-path mode, constrained to trusted official ESI hosts and safe URL handling.
- Never imply that a skill queue can be edited, ships can be flown, or other in-game actions can be performed unless the current official API explicitly exposes those actions.
- Provide an operation discovery experience (`api list`, `api describe`, search/filter, examples) so broad coverage remains usable.

## HTTP correctness, caching, and rate control

- Use one configurable HTTP client with sensible dial, TLS, response-header, and overall request timeouts.
- Send an identifiable, configurable `User-Agent` with a project name/version and optional contact URL, following CCP guidance.
- Honor `ETag`, `If-None-Match`, `Expires`, `Cache-Control`, and relevant ESI caching headers. Cache by normalized URL, selected character/auth context, compatibility date, and any headers affecting representation. Never serve another character's private data from cache.
- Handle 304 responses from a validated cache entry; allow `--no-cache`.
- Respect current CCP throttling, error-limit, retry, and backoff guidance. Interpret actual response headers rather than hard-coding historical limits.
- Retry only safe/idempotent requests by default for transient network errors, 429/420/5xx when appropriate, honoring `Retry-After` and jittered exponential backoff. Do **not** blindly retry non-idempotent writes.
- Bound concurrent requests and pagination. Support cancellation via context and Ctrl-C.
- Return useful API errors including HTTP status, operation, CCP error body (redacted as needed), and retry guidance.
- Restrict OAuth and ESI requests to validated HTTPS hosts (except the local loopback callback); prevent credential leakage through redirects to untrusted hosts.
- Support `datasource=tranquility` by default; validate any other datasource against currently supported official values.

## Suggested repository structure

```text
cmd/eve/main.go
internal/cli/root.go
internal/cli/auth.go
internal/cli/api.go
internal/cli/characters.go
internal/cli/config.go
internal/auth/oauth.go
internal/auth/jwt.go
internal/auth/store.go
internal/auth/profiles.go
internal/esi/client.go
internal/esi/operations.go
internal/esi/parameters.go
internal/esi/pagination.go
internal/esi/cache.go
internal/esi/retry.go
internal/spec/loader.go
internal/spec/registry.go
internal/output/format.go
internal/config/config.go
internal/testutil/...
spec/                    # pinned, generated official spec snapshot
scripts/                 # spec refresh and generation tooling
.github/workflows/ci.yml
AGENTS.md
README.md
go.mod
go.sum
Makefile
```

Keep packages cohesive and dependencies flowing inward. Avoid package cycles and global mutable state. Use interfaces at external boundaries (HTTP transport, credential store, browser opener, clock) where they materially improve tests; do not create unnecessary abstractions.

## Implementation order

### Phase 1 — Working foundation

- Initialize Go module, Cobra commands, config, logger, version, build/test/lint targets, and README.
- Implement a reliable HTTP client and at least one unauthenticated ESI request.
- Implement `api list`, `api describe`, and generic `api call/get` with `param=value` parsing from a pinned official spec.
- Provide JSON output, validation, useful errors, and mocked HTTP tests.

### Phase 2 — Authentication and profiles

- Implement SSO PKCE, callback handling, JWT validation, credential storage, refresh, logout, and multi-character selection.
- Implement an authenticated character endpoint and missing-scope errors.
- Test token refresh, rotation, expired tokens, failed state validation, and concurrent refresh.

### Phase 3 — Full generic API surface

- Support all currently documented HTTP methods, body formats, typed parameters, and pagination.
- Implement compatibility date, caching, throttling, retries, scope discovery, and spec refresh.
- Make every operation in the pinned official spec discoverable and invocable or explicitly report why it is unsupported.

### Phase 4 — Ergonomics and release

- Add high-value character, skill, wallet, asset, market, and universe aliases.
- Add table/JSONL output, shell completions, man pages or command docs, and cross-platform release builds.
- Document scripting examples and EVE developer application setup.

## Testing and quality gates

- `go test ./...` passes without network access or actual EVE credentials.
- `go vet ./...` passes; run a pinned linter in CI if introduced.
- Race tests cover token refresh and shared caches (`go test -race ./...`).
- Unit tests cover argument parsing, first-`=` splitting, repeated keys, URL encoding, body parsing, missing/unknown parameters, and operation resolution.
- HTTP contract tests use `httptest` for public/private operations, error responses, 304 cache hits, pagination, 420/429 behavior, 5xx retries, and non-idempotent writes.
- OAuth tests cover PKCE, CSRF state mismatch, JWT validation with mock JWKS, token expiry, rotation, revocation, and multi-character isolation.
- Golden tests cover JSON output and stable CLI help.
- Spec conformance tests enumerate every bundled operation and verify that it can be resolved, described, and either invoked by the generic dispatcher or rejected with an explicit, tested limitation.
- Integration tests against live ESI are opt-in, read-only by default, and excluded from CI unless credentials are intentionally provisioned.
- Never include real tokens, personal character data, or private API responses in fixtures or commits.

## Security and side-effect policy

- Read-only commands may execute immediately.
- API write operations (`POST`, `PUT`, `DELETE`) must be clearly identified in help and diagnostics. Provide `--dry-run` to print a redacted request preview; use an explicit `--yes` confirmation bypass only for commands that otherwise prompt. Do not prompt for every write in non-interactive automation if the user explicitly invokes the raw write command; document this policy and distinguish destructive operations.
- No arbitrary shell execution, dynamic plugins, or third-party ESI hosts as part of normal API dispatch.
- No automatic scope expansion, secret printing, or silent profile switching.
- Do not add analytics or telemetry by default.

## Documentation expectations

README must include installation, build, EVE developer app registration, redirect URI configuration, scope selection, first login, character selection, common public and authenticated examples, scripting with `jq`, pagination, troubleshooting, security/storage tradeoffs, and API limitations.

Every user-facing command must have useful `--help`, at least one realistic example, and a clear distinction between arguments supplied as `param=value` and global flags.

## Agent execution rules

1. Before implementing a feature, inspect the existing code and current official documentation/spec for relevant contracts.
2. Prefer incremental, compilable changes over sweeping rewrites.
3. Do not guess operation IDs, required scopes, or endpoint response shapes. Derive them from the pinned spec and tests.
4. Keep secrets out of the repository, fixtures, command examples, and output.
5. After each substantial change, run formatting, tests, and vet; report any failures accurately.
6. When ESI or SSO documentation conflicts with assumptions in this file, follow the official contract and update documentation/tests.
7. Implement the generic API foundation before adding numerous custom wrappers.
8. Keep the CLI useful offline for `--help`, operation discovery, and cached spec inspection.
9. Maintain backward-compatible command names and machine-readable output unless a documented breaking change is necessary.
10. Favor clear Go code, small packages, explicit errors, and maintainable tests over clever metaprogramming.

## Definition of done

A user can build the CLI, configure an EVE developer client ID, authenticate one or more characters using EVE SSO, switch profiles, automatically refresh tokens, discover available official ESI operations, invoke documented endpoints using `param=value` arguments, send structured bodies where required, retrieve paginated results, and pipe clean JSON into scripts. All of this must be tested without live credentials, with official API versioning and scope restrictions respected.
