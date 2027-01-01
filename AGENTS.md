# AGENTS.md

Guidance for AI coding agents working in this repository.

## Project

dpad (`dp`) is a Go CLI and terminal UI that enhances the Docker CLI.
`ps`, `images`, `stats` and `logs` are reimplemented against the Docker Engine
API; any other command or flag is passed through to the `docker` binary. Running
`dp` with no arguments opens a full-screen TUI built on Bubble Tea, Bubbles and
Lip Gloss v2.

Setup instructions for macOS, Linux and Windows are in
[docs/local-development.md](docs/local-development.md).

## Layout

| Path | Contents |
|---|---|
| `main.go` | entry point |
| `cmd/` | cobra commands and the routing that sends unknown commands to `docker` |
| `internal/config/` | the optional `config.yaml`: mouse setting, theme and custom commands |
| `internal/docker/` | Engine API client, docker-context resolution, stats math, events, log streaming |
| `internal/passthrough/` | executes the real `docker` binary |
| `internal/render/` | styles from the active theme, ANSI-aware table, formatters, log-level highlighting |
| `internal/theme/` | loads and validates theme files (built-in and the user's own) |
| `internal/sortx/` | sort keys shared by the CLI and the TUI |
| `internal/tui/` | the Bubble Tea app (`app.go`) and its views |
| `themes/` | built-in color themes, one YAML file each, embedded in the binary |
| `testenv/` | demo compose environment (`make demo-up`) |
| `scripts/screenshots/` | regenerates `docs/images` from the demo (`make screenshots`) |
| `scripts/promo/` | the promo video and the code that renders it; its empty `go.mod` keeps the video out of `go install` downloads |
| `website/` | the dpad.sh site: page sources in `pages/`, built into plain HTML in `public/` by `make website`, served by Cloudflare ([docs/website.md](docs/website.md)) |

## Commands

```sh
make build    # → bin/dpad
make test
make vet
make lint     # golangci-lint, version pinned in the Makefile
make vuln     # govulncheck
make website  # copy docs/images into the website after make screenshots
make perf BASE=v0.25.0  # binary size and benchmarks against an earlier release
```

Run `make test vet lint` before considering a change done. CI runs the same
checks (`.github/workflows/`).

## Code style

- Follow `gofmt` and the linters configured in `.golangci.yml`.
- Keep comments rare; explain why, not what.
- Don't add abstractions, options or error handling the change doesn't need.
- Take colors from the theme (`render` styles, `render.Theme()`), never
  hard-coded values; [docs/themes.md](docs/themes.md) lists the roles.
- Website changes use `docs(website):` so they don't cut a release. Keep the
  site free of analytics and third-party requests. Edit pages in
  `website/pages/` and run `make website`; don't hand-edit the HTML, sitemap or
  assets it writes under `website/public/`.
- When a change alters behavior a guide in `website/pages/docs/` describes,
  update that guide and its `updated:` date in the same pull request.
- Sort slices of structs with `internal/sortslice` rather than
  `slices.SortFunc`, which compiles its sort code again for each struct type.
  Hot paths that sort on every tick (`sortx`) keep `slices` for speed.
- Add or update tests next to the code you change (`*_test.go`). Tests use fakes
  (`fake_test.go`) rather than a live Docker daemon.
- A change that adds work to a per-frame or per-tick path adds or extends a
  benchmark. Keep existing benchmark names, so `make perf` can compare old
  releases.

## Commits

Use [Conventional Commits](https://www.conventionalcommits.org/):

```
<type>(<optional scope>): <imperative summary>

<optional body explaining why>
```

Types: `feat`, `fix`, `refactor`, `perf`, `test`, `docs`, `build`, `ci`,
`chore`. Scope is the area touched, e.g. `tui`, `stats`, `render`, `docker`.
Mark breaking changes with `!` after the type/scope.

Examples:

```
fix(stats): show 0% CPU for a stream's first sample
feat(tui): add an images view
docs: add Linux and Windows setup steps
```

Keep each commit to one logical change.

Every pull request links an issue labelled `approved` (`Closes #123` in the
description) unless it is labelled `trivial`; see
[CONTRIBUTING.md](CONTRIBUTING.md#issue-first). The `PR policy` workflow checks
this and the Conventional Commit title.

Do not add `Co-Authored-By`, `Claude-Session` or other attribution trailers to
commit messages. Do not add attribution lines, such as "Generated with Claude
Code" footers, "Requested by" lines or attribution comments, to issues, pull
request descriptions, or comments on either.

## Releases

Successful CI on `main` publishes the initial release as `v0.1.0`. After that,
the highest-impact Conventional Commit since the last release sets the version:

| Commit | Example starting at v0.1.0 |
|---|---|
| `fix:`, `perf:` | v0.1.1 |
| `feat:` | v0.2.0 |
| Any conventional type with `!` or a `BREAKING CHANGE:` footer | v1.0.0 |
| Other types, including `docs:`, `chore:`, `ci:`, and `test:` | No release |

Only commits that change what ships count: Go code outside tests (`main.go`,
`cmd/`, `internal/`, `themes/`), `go.mod`, `go.sum` and the archive build
(`scripts/release/build.sh`, `scripts/release/zip/`). A `feat:` or `fix:`
that touches only docs, the README, `website/`, CI, tests or other scripts
cuts no release; `shipsInRelease` in `scripts/release/version.cjs` holds the
list, so add any new Go package directory there.

Use a conventional PR title when squash-merging and preserve any breaking-change
footer in the final commit. For regular merges, the commits on the branch count.
GitHub generates the release notes from merged PRs. The release job cross-builds
the binaries, uploads them and their SHA-256 checksums to a draft, then publishes
the release. A failed job can be rerun from Actions.
