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

The tag triggers CI, image publishing, and native GitHub Release packages. The image's
`eve version` and OCI version label contain the version without the `v` prefix.
Default-branch images report `0.1.0-dev+<commit-sha>`. Local builds default to
`0.1.0-dev`; set the version explicitly when building release binaries or images:

```sh
make release VERSION=0.1.0
docker build --build-arg VERSION=0.1.0 -t eve-cli:0.1.0 .
```

## Native release packages

After Linux tests, vet, and the build pass, the tag workflow builds
Linux, macOS (`darwin`), and Windows binaries for both `amd64` and `arm64`.
Image publishing and native release packaging run in parallel. macOS and Windows
checks run independently and report failures without gating publication.
Linux/macOS archives are `.tar.gz`; Windows archives are `.zip` and contain
`eve.exe`. Each archive also includes `README.md`, `docs/reference.md`,
`docs/releasing.md`, and `docs/documentation.md`. No configuration, credentials, caches, or other workspace
files are included.

Asset names include the complete version, without `v`, for example:

```text
eve-cli_0.1.0_linux_amd64.tar.gz
eve-cli_0.1.0_darwin_arm64.tar.gz
eve-cli_0.1.0_windows_amd64.zip
SHA256SUMS
```

`SHA256SUMS` lists all six archives. The packaging tool uses only Go's standard
library and `go build`, disables CGO, and injects the exact version into every
binary. It validates full SemVer, including prerelease/build metadata, before
building. Fixed archive timestamps and modes avoid local file metadata changing
checksums; fully reproducible binaries across different toolchains/environments
are not guaranteed. Packages are unsigned and do not include attestations.

Build the same packages locally without publishing:

```sh
make package VERSION=0.1.0
# Or choose a different, new output directory:
go run ./scripts/package-release -version 0.2.0-rc.1 -output dist-rc
```

Run from the repository root with the pinned Go toolchain. The output directory
must not exist; this avoids overwriting earlier artifacts. Build failures and
cancellation remove the partial directory created by that invocation. Ordinary
`make release` continues to build the three original unarchived binaries under
`bin/`; `make package` builds all six release archives.

Publishing uses `gh` and the built-in `GITHUB_TOKEN` with `contents: write`.
The workflow requires the tag to already exist, creates a draft, uploads the
assets, then publishes it with generated release notes. A failed upload leaves
the release unpublished. Prereleases are marked as such and never become
GitHub's latest release; stable releases become latest. Build metadata alone
does not make a version a prerelease.

Existing releases are not replaced by a workflow rerun. If a run leaves an
incomplete draft, inspect and delete that draft before rerunning the release job;
do not delete or overwrite a published release or move its tag. No local build
command creates tags, pushes commits, or publishes releases. See the
[GitHub CLI release commands](https://cli.github.com/manual/gh_release_create).

## Image publishing

CI publishes Linux amd64 and arm64 OCI images to `ghcr.io/neoscrib/eve-cli` after
the Linux checks pass. macOS and Windows checks run independently. Publishing uses the built-in
`GITHUB_TOKEN` with `packages: write`; no extra registry secret is needed.
The GHCR package must be public for anonymous pulls.

The non-root runtime includes statically linked BusyBox utilities and a
Bourne-compatible `/bin/sh`. Use `--entrypoint /bin/sh` to start a shell; the
default entrypoint remains the CLI at `/eve`. Shell utilities are copied for each
target architecture without executing target-platform commands during the build.

Each tag selects the correct image for the host architecture automatically. The
Go builder cross-compiles both binaries on its native platform; image builds do
not need QEMU. You can build the same multi-platform image locally with:

```sh
docker buildx build --platform linux/amd64,linux/arm64 \
  --build-arg VERSION=0.1.0 --output type=oci,dest=eve-cli.oci.tar .
```

BuildKit also attaches provenance attestations. GHCR may list these as extra
`unknown/unknown` entries alongside `linux/amd64` and `linux/arm64`; they are build
metadata rather than runnable images. See
[Docker's attestation storage format](https://docs.docker.com/build/metadata/attestations/attestation-storage/).

| Git ref | Image tags |
| --- | --- |
| `v0.1.0` | `0.1.0`, `0.1`, `latest` |
| `v0.2.0-rc.1` | `0.2.0-rc.1` |
| Default branch | `edge`, full commit SHA |

`latest` follows the most recently published stable release. Prereleases and
development builds do not update it. Invalid release tags fail before publishing.
SemVer build metadata is preserved in the binary version and OCI label but
omitted from image tags. See [GitHub’s publishing guide](https://docs.github.com/en/actions/tutorials/publish-packages/publish-docker-images#publishing-images-to-github-packages).
