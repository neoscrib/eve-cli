# EVE CLI

Explore EVE Online's official ESI API from your terminal. Look up public universe
and market data, read your characters' skills and assets, find mission agents,
and pipe JSON into scripts.

`eve` discovers operations and their parameters from CCP's bundled API
specification, so you can browse available endpoints without logging in. Private
character data requires EVE SSO authorization. This is an early release; see
[limitations](#limitations) before relying on it in automation.

This is an independent community project, not an official CCP Games product.

## Get started

- [Download a release](#install-a-release-binary), [install from source](#install-from-source), or [run with Docker](#run-with-docker).
- Try a public request: `eve api get /status`.
- [Log in](#log-in-to-your-character) to access your character's data.
- Browse the [CLI reference site](https://neoscrib.github.io/eve-cli/) for commands and search,
  or read the [offline behavior reference](docs/reference.md).

**No developer application setup is needed for normal login.** The CLI bundles a
public client ID and uses EVE SSO's
[Authorization Code with PKCE flow](https://developers.eveonline.com/docs/services/sso/#authorization-code-with-pkce).
No client secret is needed. Public API requests need no login.

## Install a release binary

Download an available version from [GitHub Releases](https://github.com/neoscrib/eve-cli/releases),
along with its `SHA256SUMS` file. If no release has been published yet, use the
[source installation](#install-from-source) below.

Choose the archive for your operating system and CPU:

| System | Archive suffix |
| --- | --- |
| Linux, Intel/AMD 64-bit | `linux_amd64.tar.gz` |
| Linux, ARM 64-bit | `linux_arm64.tar.gz` |
| macOS, Intel | `darwin_amd64.tar.gz` |
| macOS, Apple silicon | `darwin_arm64.tar.gz` |
| Windows, Intel/AMD 64-bit | `windows_amd64.zip` |
| Windows, ARM 64-bit | `windows_arm64.zip` |

Files are named `eve-cli_VERSION_SYSTEM_ARCH` with the extension above. Compute
the archive's SHA-256 hash and compare it with its entry in `SHA256SUMS`:

```sh
# Linux (replace VERSION with the downloaded version):
sha256sum eve-cli_VERSION_linux_amd64.tar.gz
# macOS:
shasum -a 256 eve-cli_VERSION_darwin_arm64.tar.gz
```

On PowerShell, use `Get-FileHash .\eve-cli_VERSION_windows_amd64.zip -Algorithm SHA256`.
Extract the archive into a new directory, place `eve` (`eve.exe` on Windows) in a
directory on your `PATH`, and run `eve version` followed by `eve api get /status`.
Archives include the README and command reference. Binaries are unsigned; checksums
detect changes to the downloaded files and are not code signatures.

## Install from source

Install Git and Go **1.26.8 or newer**, then run:

```sh
git clone https://github.com/neoscrib/eve-cli.git
cd eve-cli
go install ./cmd/eve
eve version
eve api get /status
```

Add Go's binary directory (`go env GOPATH`, followed by `/bin`) to your `PATH` if
`eve` is not found. On Windows, the executable is `eve.exe`.

To build in the checkout without installing:

```sh
go build -o bin/eve ./cmd/eve
./bin/eve --help
```

The examples below assume `eve` is on your `PATH`. If that name conflicts with
another command, build with `go build -o bin/eve-cli ./cmd/eve` and substitute
`eve-cli` in the examples.

## Log in to your character

Authorize your character with the permissions needed for your commands:

```sh
eve auth login --scopes esi-skills.read_skills.v1,esi-skills.read_skillqueue.v1
eve character skills --output table
eve character skillqueue --output table
```

Login opens your system browser, asks you to choose a character and approve the
requested scopes, and saves that character's authorization. Access tokens refresh automatically.
Your first character becomes the default.

The bundled application uses `http://127.0.0.1:42832/callback`. You do not need to
create `config.json` before logging in; defaults are available without a config
file. `eve config set` creates that file when you customize a setting.

### Scopes and multiple characters

```sh
eve auth scopes
eve api describe GetCharactersCharacterIdSkills
eve characters list
eve characters use 'Your Pilot Name'
eve character skills --character 'Your Pilot Name'
eve auth status
```

Log in again to add another character. Later logins do not change the current
default. Select a character with `--character`, `EVE_CHARACTER_ID`, or
`characters use`, in that order of precedence.

To add permissions, log in again with the **complete set** you want to retain.
A login without scopes requests identity only. `--all-scopes` requests all scopes in the loaded
specification, including write permissions; prefer the scopes your commands need.

### Optional: use your own developer application

For a fork, custom application identity, or different callback, register an
application at [EVE Developers](https://developers.eveonline.com/):

1. Register `http://127.0.0.1:42832/callback`, or another numeric loopback address
   and explicit port supported by the CLI.
2. Enable the scopes your commands need in that application's registration.
3. Configure its client ID and matching callback, then log in:

```sh
eve config set client_id YOUR_CLIENT_ID
eve config set redirect_uri http://127.0.0.1:42832/callback
eve auth login --scopes esi-skills.read_skills.v1,esi-skills.read_skillqueue.v1
```

Client ID selection is **`EVE_CLIENT_ID` → configured `client_id` → bundled
default**. A missing or empty configured ID uses the bundled default. Existing
custom client IDs are preserved. No client secret is used, even if the portal
supplies one. Changing application IDs requires reauthorization; credentials
issued to one application cannot be silently reused by another.

Keep the redirect URL identical in the portal and CLI configuration; `localhost`
is not interchangeable with `127.0.0.1`. The CLI does not automatically load
`.env` files. If a requested scope is not enabled for the bundled application,
report it to the maintainers or use your own application with that scope enabled.

### Headless login and credential storage

The default token store is macOS Keychain, Windows Credential Manager, or Linux
Secret Service. Linux needs a running, unlocked Secret Service and D-Bus session.
For a machine without a supported credential store, explicitly choose file storage
**before login**:

```sh
eve config set credential_store file
eve auth login --manual --no-browser \
  --scopes esi-skills.read_skills.v1,esi-skills.read_skillqueue.v1
```

Open the printed authorization URL in your browser. After approving access,
the browser may show a connection error because manual mode has no callback
listener. Copy the complete final URL from the browser's address bar, paste it
into the waiting CLI, and press Enter. Do not share or save that temporary URL.

File storage keeps tokens in plaintext, protected by file permissions. On Unix,
the profile directory must be mode `0700` and its files `0600`. On Windows,
restrict access with a user-only directory ACL. Do not change an existing
profile's storage backend without first logging it out; tokens are not migrated.

## Run with Docker

The image includes `eve` as its entrypoint, so pass CLI arguments directly.
It runs as a non-root user and supports **Linux amd64 and arm64**. Docker selects
the matching image for your host automatically.

The image also includes a Bourne-compatible BusyBox shell at `/bin/sh`. To open
an interactive shell or run a shell script, override the CLI entrypoint:

```sh
docker run --rm -it --entrypoint /bin/sh eve-cli:local
docker run --rm --entrypoint /bin/sh eve-cli:local -c '/eve version'
```

Inside the shell, invoke the CLI as `/eve`.

### Build and try a public request

From a source checkout:

```sh
docker build -t eve-cli:local .
docker run --rm eve-cli:local version
docker run --rm eve-cli:local api get /status
docker run --rm eve-cli:local api list filter=skills
```

Once CI has published images, you can use `ghcr.io/neoscrib/eve-cli:edge` instead
of `eve-cli:local`. `edge` tracks the default branch. Stable releases publish
`latest` and version tags such as `0.1.0`; prereleases such as `0.2.0-rc.1` do
not update `latest`. Use a specific version for repeatable deployments. No images
are available until the corresponding workflow has run successfully.

### Persist configuration and log in

Containers do not have access to your host's OS credential store. Use an isolated,
writable configuration directory with the explicit file backend. The following
example is for **Linux or macOS with a POSIX shell**; it runs as your host user to
keep bind-mounted file permissions consistent:

```sh
mkdir -p "$HOME/.config/eve-cli-docker" "$HOME/.cache/eve-cli-docker"
chmod 700 "$HOME/.config/eve-cli-docker" "$HOME/.cache/eve-cli-docker"

eve_docker() {
  docker run --rm -i \
    --user "$(id -u):$(id -g)" \
    --env XDG_CONFIG_HOME=/config \
    --env XDG_CACHE_HOME=/cache \
    --mount "type=bind,src=$HOME/.config/eve-cli-docker,dst=/config/eve" \
    --mount "type=bind,src=$HOME/.cache/eve-cli-docker,dst=/cache/eve" \
    eve-cli:local "$@"
}

eve_docker config set credential_store file
eve_docker auth login --manual --no-browser \
  --scopes esi-skills.read_skills.v1,esi-skills.read_skillqueue.v1

eve_docker characters list
eve_docker character skills --output table
```

The bundled client ID and callback work in Docker too; no developer application
registration is needed. Follow the [manual login instructions](#headless-login-and-credential-storage) to
paste the callback URL into the running container. Manual login needs no published
Docker ports or browser inside the image. Keep using the same directory between
runs so refreshed tokens and character selections persist. The second mount keeps
public name lookups and the downloaded NPC agent directory between runs.

On Windows, these commands can be used from WSL with directories on its Linux
filesystem. The POSIX function and `id` commands do not apply to PowerShell, and
Windows bind mounts may not provide the Unix permissions the file backend checks.
Native Windows installation uses the OS credential store and is usually the
simpler option for interactive login.

Do not mount an existing keyring-backed profile and expect its credentials to
work. Use a separate file-backed profile, and protect the directory and backups
as you would account credentials. Token refresh needs write access, so a read-only
configuration mount is insufficient.

## Common commands

### Character shortcuts

```sh
eve character --help
eve character skills --output table
eve character skillqueue --output table
eve character wallet
eve character assets --all-pages --max-pages 20
eve character wallet journal --all-pages --max-pages 20
eve character wallet transactions
eve character mail get mail_id=YOUR_MAIL_ID
eve character contracts items contract_id=YOUR_CONTRACT_ID
eve character industry jobs include_completed=true
eve character skillqueue --character 'Your Pilot Name' --output md
eve character assets --help
```

`character` (singular) reads character data; `characters` (plural) manages your
saved profiles. Shortcuts are discovered from character GET routes in the loaded
specification, including skills, skill queue, wallet, assets, location, ship,
standings, and nested resources such as wallet journals and mail details.
Required scopes, parameter types, and available shortcuts
appear in help and shell completion. Enable the appropriate scopes with
`eve auth login` before accessing each protected resource.

These commands use the same dispatcher as `eve api call`, including character
selection, token refresh, validation, pagination, `--dry-run`, `--jq`, and output
formats. JSON remains the default. Public character lookups such as `portrait`
require an explicit `character_id=...` or `--character`; protected lookups use the
active profile by default. Additional path IDs, such as mail, contract, or event
IDs, must be supplied explicitly; obtain them from the corresponding list command.
Replace `YOUR_MAIL_ID` and `YOUR_CONTRACT_ID` in the examples with those IDs.
Bare commands retain their behavior: `character wallet` reads the balance,
`character mail` lists messages, and `character mail get mail_id=...` reads one.
`character get character_id=...` retrieves a character's public information.
Writes remain under `eve api`. Skill queue access is read-only.

### Corporation, market, and universe shortcuts

```sh
eve corporation get corporation_id=1000033
eve corporation assets corporation_id=YOUR_CORPORATION_ID --all-pages
eve market orders region_id=10000002 order_type=sell type_id=34 --output table
eve market history region_id=10000002 type_id=34
eve universe types get type_id=34
eve universe systems get system_id=30000142
eve universe regions
eve universe types --page 1
eve corporation --help
eve market --help
eve universe --help
```

These read-only shortcuts are also generated from the loaded specification. Route
names become command names, and IDs stay explicit `param=value` arguments. Where
a resource supports both a catalog and an individual lookup, the bare command
lists entries and its `get` subcommand retrieves one: `eve universe types` versus
`eve universe types get type_id=34`. Nested routes become nested commands, such as
`eve corporation wallets journal corporation_id=... division=1`.

Replace `YOUR_CORPORATION_ID` with your actual corporation ID. `--character`
chooses the character authorizing a protected request; it does **not** supply a
corporation, region, structure, or other ID. Character IDs outside character
routes must also be explicit. Public requests send no character token. Private
corporation data requires the documented scopes and any in-game roles enforced
by ESI; a scope grant alone does not guarantee access.

Use each command's `--help` for parameter types and required scopes. All standard
request previews, output formats, queries, and supported pagination options work
through the same generic dispatcher. Writes remain under `eve api`.

### Discover operations and supply parameters

```sh
eve api list filter=skills
eve api describe GetCharactersCharacterIdSkills
eve api call GetCharactersCharacterIdSkills
eve api get /markets/10000002/orders order_type=sell type_id=34 page=1
```

Positional arguments use `key=value`; global options use flags such as
`--output table`. Arguments split at the first `=`, so values may contain `=`.
Use `path.`, `query.`, or `header.` prefixes when a parameter name is ambiguous.
The selected profile fills an appropriate missing character ID for protected
character endpoints; corporation and other IDs are not inferred.

### Bodies and request previews

```sh
eve api post /universe/names --body '[34,35,36]'
eve api post /universe/names --body-file ids.json --dry-run
# Preview creating a mail label; remove --dry-run to send the write:
eve api post /characters/12345678/mail/labels \
  'body.name=CLI label' 'body.color=#ffffff' --dry-run
```

The first example is a public name lookup that uses HTTP POST. Other POST, PUT,
and DELETE operations can change game data: read `api describe` and inspect a
redacted preview with `--dry-run` before invoking an unfamiliar operation.
Explicit API invocations do not prompt for confirmation. JSON bodies use `--body`
or `--body-file` (`-` reads stdin). For object bodies, use documented
`body.field=value` arguments instead: strings stay literal, while numbers and
booleans follow the schema. Dots address nested objects; repeat scalar-array
fields for each item. Arrays of objects require a JSON array value. Do not mix
field assignments with `--body` or `--body-file`. The
[reference](docs/reference.md#body-field-arguments) covers syntax and limits.

### Output, scripting, and pagination

```sh
eve api get /status --compact | jq '.players'
eve api call GetCharactersCharacterIdSkills --output md
eve api call GetCharactersCharacterIdSkills \
  --jq '.skills | map(select(.trained_skill_level < 5))'
eve api get /markets/10000002/orders order_type=sell type_id=34 \
  --all-pages --max-pages 20 --output jsonl
```

JSON is the default. `jsonl`, `table`, `md`/`markdown`, and `raw` are also available;
YAML is not implemented. Diagnostics go to stderr, leaving JSON stdout suitable
for scripts. Embedded `--jq` needs no separate executable; the first example uses
an external `jq` installation.

Use `--page N` for a numbered page, or `--all-pages --max-pages N` to collect a
bounded aggregate. Page-number routes use `X-Pages`; modern cursor routes follow
the documented `before`/`after` tokens:

```sh
eve api get /freelance-jobs limit=100 --all-pages --max-pages 20
eve corporation projects corporation_id=YOUR_CORPORATION_ID --all-pages --max-pages 20
```

Cursor scans walk backwards by default, or forwards when you supply `after=TOKEN`.
`--all-pages` extracts the record array from a cursor envelope and returns one
combined array (or one record per line with JSONL). Single-page requests retain
the envelope and its cursor tokens; use those when saving sync checkpoints.

The default maximum is 100 pages, with a hard maximum of 1000. Cursor scans count
the empty terminal page toward that limit. Limits, malformed pages, repeated
cursors, or later request failures emit no partial result.

Wallet transactions and mail headers also support bounded backward scans:

```sh
eve character wallet transactions --all-pages --max-pages 20
eve corporation wallets transactions corporation_id=YOUR_CORPORATION_ID division=1 \
  --all-pages --max-pages 20 --output jsonl
eve character mail labels=1 --all-pages --max-pages 20
```

These commands require the corresponding wallet or mail scopes. Optional
`from_id=TRANSACTION_ID` and `last_mail_id=MAIL_ID` arguments start at an older
boundary. Wallet boundary duplicates appear only once; mail scans continue until
an empty page. The terminal request counts toward `--max-pages`. Exports include
only records currently available from ESI.
See the [reference](docs/reference.md#output-and-automation) for exit codes.

### Find NPC mission agents

Authorize `esi-characters.read_standings.v1` and `esi-skills.read_skills.v1`,
together with any scopes you want to
retain. Download the public agent directory explicitly before browsing:

```sh
eve auth login --scopes esi-characters.read_standings.v1,esi-skills.read_skills.v1
eve agents update
eve agents level=3 division=security near=Jita jumps=10 --output table
eve agents progression division=security near=Jita jumps=10 --output table
```

The initial static-data download can be around 100 MB. Recommendations combine
that directory with your standings and active social skills. They do not report
mission history, guaranteed mission availability, or safe routes. Routes can cross
low/null security. See [agent discovery](docs/reference.md#npc-agent-discovery)
for clone-state declarations, special-agent restrictions, and other limitations.

## Configuration and security

```sh
eve config path
eve config show
eve config set user_agent 'my-eve-cli/0.1 (+https://example.com/contact)'
eve auth logout --character 'Your Pilot Name'
```

Configuration and profile files live in your OS user configuration directory.
`config show`, `auth status`, and `characters list` do not expose tokens.
Logout removes local credentials; revoke application access through EVE's
[authorized applications](https://developers.eveonline.com/authorized-apps)
when you need to withdraw consent at CCP as well.

Client IDs identify applications and are not secrets. Access tokens, refresh
tokens, callback URLs, and credential files are sensitive: never put them in
source control, images, logs, or shared examples. There is no telemetry by default.

## Troubleshooting

- **No image or `latest` tag:** build locally, or use an available published tag;
  `latest` is created by the first stable release.
- **Missing credentials or revoked login:** run `eve auth login` again with the
  scopes your commands need.
- **Missing scopes:** inspect `eve api describe <operation>`, then reauthorize
  with your complete desired set. If using a custom developer application,
  enable those scopes in its registration first.
- **Callback fails:** confirm the exact registered URL and port. Try
  `--manual --no-browser` if a local listener or browser launcher is unavailable.
- **Credential store unavailable:** unlock the OS store or explicitly choose
  file storage for a separate profile before login.
- **Container permission error:** ensure the mounted directory is writable by
  the container user and uses the required permissions.
- **Unknown operation:** use `eve api list filter=...`. Operation IDs are
  case-sensitive; old Swagger IDs and `/latest/` paths are not used.
- **Data looks stale:** ESI has server-side caching. `--no-cache` bypasses CLI
  caching, not CCP's cache.

## Limitations

Only actions exposed by the official ESI API are available. The CLI cannot edit
your skill queue or fly ships. Coverage, parameters, and required scopes come
from the bundled specification; `api list` and `api describe` work offline.

The reviewed compatibility date is **2026-08-18**. The CLI does not automatically
advance it; see [specification updates](docs/reference.md#specification-and-compatibility-policy).
Schema validation covers JSON Schema 2020-12 with documented
[format, regex, and resource limits](docs/reference.md#schema-validation-and-coverage).
Persistent private-response caching is not implemented. ESI does not expose your subscription
state, and agent eligibility calculations cannot prove every in-game restriction.

## Development

`make check` runs tests, vet, and race checks without live EVE credentials.
CI runs tests, vet, and builds on Linux, macOS, and Windows. Race checks are
available locally with `make race` and are excluded from CI.
Image and release publishing depend only on Linux checks; Windows and macOS
checks run independently and remain visible in the workflow results.
Build with `make build`, or use
`make package VERSION=0.1.0` for release archives and checksums in a new `dist/`
directory. `make release VERSION=0.1.0` retains the original three raw-binary builds.

The VitePress CLI reference is built from the command tree and bundled spec:

```sh
npm ci
npm run docs:dev
```

Documentation needs Node 26 or newer and Go; the CLI itself does not need Node.
See [documentation maintenance and Pages deployment](docs/documentation.md).

For release tags, image publishing, and version policy, see the
[maintainer release guide](docs/releasing.md). Detailed command behavior is in the
[reference](docs/reference.md). Report issues at
[neoscrib/eve-cli](https://github.com/neoscrib/eve-cli/issues).
