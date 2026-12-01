# Get started

`eve` explores EVE Online's official ESI API. Public endpoints need no login;
character data requires EVE SSO authorization. The CLI includes a public client
ID and uses PKCE, so normal login needs no client secret or developer-app setup.

## Install

Download an available archive and `SHA256SUMS` from
[GitHub Releases](https://github.com/neoscrib/eve-cli/releases). Choose `amd64` for
Intel/AMD 64-bit, or `arm64` for ARM 64-bit. macOS archives use the name `darwin`.
Compare the archive's SHA-256 hash with its manifest entry, extract it, and put
`eve` (`eve.exe` on Windows) on your `PATH`.

If no release is available yet, build from source with Go **1.26.8 or newer**:

```sh
git clone https://github.com/neoscrib/eve-cli.git
cd eve-cli
go install ./cmd/eve
```

Go installs the binary under `$(go env GOPATH)/bin`; add that directory to your
`PATH` if needed. On PowerShell, inspect `go env GOPATH` and add its `bin` directory.

```sh
eve version
eve api get /status
```

Docker instructions and storage examples are in the
[repository README](https://github.com/neoscrib/eve-cli#run-with-docker).

## Authorize a character

Request the scopes needed for the commands you want to use:

```sh
eve auth login --scopes esi-skills.read_skills.v1,esi-skills.read_skillqueue.v1
eve characters list
eve character skills --output table
eve character skillqueue --output table
```

Login opens the system browser. Credentials use the OS credential store by
default. Repeat login to add another character, then select a profile explicitly:

```sh
eve characters use 'Your Pilot Name'
eve character skillqueue --character 'Your Pilot Name'
```

See [authentication and profiles](../reference.md#eve-sso-and-character-profiles)
for headless login, file storage, additional scopes, and custom developer apps.
Missing scopes require reauthorization; they cannot be silently added to a token.

## Discover commands and operations

```sh
eve --help
eve character --help
eve api list filter=skills
eve api describe GetCharactersCharacterIdSkills
eve api call GetCharactersCharacterIdSkills
```

The [CLI reference](../commands/index.md) includes command syntax, examples,
local flags, and inherited global options. Shortcut pages also identify their
underlying operation, endpoint, parameters, and required scopes.

Arguments use `param=value` and split at the first `=`. Flags use normal CLI
syntax, such as `--output table`:

```sh
eve market orders region_id=10000002 order_type=sell type_id=34 \
  --all-pages --max-pages 20 --output jsonl
```

JSON is the default; diagnostics go to stderr. See
[output and pagination](../reference.md#output-and-automation) for formats and limits.

## Preview writes

An explicit API write sends the request without a confirmation prompt. Use
`--dry-run` to inspect it first:

```sh
eve api post /characters/12345678/mail/labels \
  'body.name=CLI label' 'body.color=#ffffff' --dry-run
```

Replace the example character ID with your own. Sending this write requires the
matching character profile and the scopes documented by ESI. The preview does
not create a label. Read [body arguments](../reference.md#body-field-arguments)
before scripting writes.

## Next steps

- [Browse every command](../commands/index.md).
- [Filter and reshape JSON with jq](../reference.md#filter-and-reshape-json-with-jq).
- [Find NPC agents](../reference.md#npc-agent-discovery).
- [Understand configuration and caching](../reference.md#configuration).
- [Troubleshoot common errors](../reference.md#troubleshooting).
