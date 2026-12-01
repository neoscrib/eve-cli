# Maintainer release guide

See the [README](../README.md) for user installation and Docker usage.

## Versioning and releases

Releases use [Semantic Versioning](https://semver.org/), with Git tags as the
source of truth: `v0.1.0`, `v0.1.1`, or `v0.2.0-rc.1`. The public interface is
the documented commands, flags, JSON output, and exit codes. While below 1.0,
use minor releases for breaking changes or features and patches for compatible
fixes. From 1.0 onward, breaking changes require a major release. Never move an
existing release tag; publish a new version.

After committing and reviewing a release, create and push its tag:

```sh
git tag -a v0.1.0 -m 'Release v0.1.0'
git push origin v0.1.0
```

The tag triggers CI and image publishing after tests pass. The image's
`eve version` and OCI version label contain the version without the `v` prefix.
Default-branch images report `0.1.0-dev+<commit-sha>`. Local builds default to
`0.1.0-dev`; set the version explicitly when building release binaries or images:

```sh
make release VERSION=0.1.0
docker build --build-arg VERSION=0.1.0 -t eve-cli:0.1.0 .
```

## Image publishing

CI publishes Linux amd64 OCI images to `ghcr.io/neoscrib/eve-cli` after the
Linux, macOS, and Windows checks pass. Publishing uses the built-in
`GITHUB_TOKEN` with `packages: write`; no extra registry secret is needed.
The GHCR package must be public for anonymous pulls.

| Git ref | Image tags |
| --- | --- |
| `v0.1.0` | `0.1.0`, `0.1`, `latest` |
| `v0.2.0-rc.1` | `0.2.0-rc.1` |
| Default branch | `edge`, full commit SHA |

`latest` follows the most recently published stable release. Prereleases and
development builds do not update it. Invalid release tags fail before publishing.
SemVer build metadata is preserved in the binary version and OCI label but
omitted from image tags. See [GitHub’s publishing guide](https://docs.github.com/en/actions/tutorials/publish-packages/publish-docker-images#publishing-images-to-github-packages).
