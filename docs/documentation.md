# Maintaining the documentation site

The VitePress site lives under `website/`. Its intended GitHub Pages URL is
`https://neoscrib.github.io/eve-cli/`. The default theme provides local search,
light/dark modes, responsive navigation, and a nested command sidebar.

## Build and preview

Use Go **1.26.8** and Node **24 or newer**. The Pages workflow uses the Node major
in `.node-version`. Install the locked documentation dependencies, then build:

```sh
npm ci
npm run docs:build
npm run docs:preview -- --host 127.0.0.1
```

Open `http://localhost:4173/eve-cli/` for the production preview.
For live editing, use `npm run docs:dev` (or `make docs-dev`). `make docs` builds
the production site. Node is only needed for documentation, not for building or
running the CLI.

VitePress is pinned to stable 1.6.4. A Vite 6.4.6 override keeps the development
toolchain patched. Revisit this override when upgrading VitePress and verify
both the dev server and production build. Commit `package-lock.json` changes
together with dependency updates.

## Sources and generated pages

- Edit `website/index.md` and `website/guide/` for landing and onboarding pages.
- Edit `docs/reference.md` and `docs/releasing.md` for behavior and release policy.
  The generator copies these into the site and adjusts their README links.
- Edit Cobra command metadata in `internal/cli/` for syntax, examples, flags,
  endpoint/scope help, and generated command pages.
- Edit `website/.vitepress/` for navigation, search, and styling.

`npm run docs:generate` runs `go run ./scripts/docs`. It uses the real command
tree, built-in configuration defaults, and the bundled official specification.
It never reads a local config file, profile, credential store, cached spec, or
SDE cache, and it never executes an API operation. Generated defaults therefore
remain portable and cannot accidentally publish a maintainer's local settings.

Command pages, the command sidebar JSON, copied references, VitePress caches, and
build output are ignored by Git. Do not edit generated pages. Re-run generation
after changing CLI metadata; `docs:build` and `docs:dev` do this automatically.
The dev server watches `website/`; while it is running, re-run `docs:generate`
after editing Go metadata or the canonical manuals under `docs/`.
Removed command pages are cleaned during generation. Source Markdown remains
available for offline reading and in native release archives.

## GitHub Pages

After pushing the repository, enable **Settings → Pages → Build and deployment →
Source → GitHub Actions** once. The `Documentation` workflow builds the site on
branch pushes and pull requests. Only a successful build on the repository's
default branch can upload and deploy a Pages artifact. Manual runs also require
the default branch to deploy. Pull requests receive a build check without
publishing or Pages write permissions.

Deployment uses GitHub's Pages artifact actions with `pages: write` and
`id-token: write`; no custom token or `gh-pages` branch is needed. Any required
review configured for the `github-pages` environment still applies. See the
[VitePress deployment guide](https://vuejs.github.io/vitepress/v1/guide/deploy#github-pages).

The project base path is `/eve-cli/` in `website/.vitepress/config.mts`. Update it
and the favicon path together if the repository name or hosting path changes.
Do not disable VitePress's dead-link checks to work around broken navigation.
