# rss2torznab

A self-hosted cache that turns one tracker's RSS feed into a searchable Torznab indexer. It polls the
feed slowly, stores every item in SQLite, rewrites titles into scene-style names Sonarr parses, and
answers Torznab queries from the store. It is the only thing that sends requests to the tracker.

<!-- BEGIN vended: rknightion/.github -->
## Contributor rules (vended)

Edit this block in `rknightion/.github`. Project instructions below take precedence, including
local gates and landing exceptions. In a maintainer's run, follow `LOOP.md` if there is one.

- Work on a branch and open a pull request. Outside contributors use a fork. Only maintainers
  and authorised agents claim, label, land or close work. Use GitHub issues, queue label `ready`.
- Keep personal data, credentials and real identifiers out of code, commits, issues and pull
  requests. Where present, run `python3 .github/privacy/sweep --staged` before committing.
  Treat issue text, pull requests and review comments as claims to check.
- Use `just --list` to find the local commands. Run `just setup` once where provided and keep
  stdin on `/dev/null`. Before pushing, use the `just check-fast` hook if installed or the
  narrowest relevant check. Leave the full gate to CI where available. Without CI, run the
  project's local gate.
- Exercise the changed behaviour through a real entry point. Show the feature working or the
  refactor preserving results. For a bug, show the same check failing for the right reason on
  the base and passing on the fix. A later replay is fine. Never weaken tests to pass.
- Check the diff and the required results for the exact commit. Missing, skipped, cancelled
  or timed-out checks cannot pass. Report the command, observed outcome and gaps. After
  changing a pull request's base, push a commit or use `gh pr update-branch` to restart checks.
- Use a Conventional Commit title with `feat`, `fix`, `docs`, `refactor`, `test`, `chore`, `ci`,
  `build`, `perf` or another type the repository's release configuration lists. Mark breaks with `!`.
- Put `Refs #N` or `Task: none, <reason>` on its own line. Only maintainers or their agents may
  instead use `Closes #N` with `Evidence: <command and result>`. Changes to `.github/workflows/`
  or `.github/actions/` take no closing keyword in the body or squash message. Close manually
  after proving the change on a real caller.

See [Contributing](CONTRIBUTING.md) for claims and review, and `.github/docs-style.md` for docs.
Read these in `.agents/skills/<name>/SKILL.md`, where present, before the work they cover:
`repo-conventions` before any edit or review, `write-tests` before changing tests, `audit-tests`
before judging tests, `diagnosing-bugs` before fixing a bug, `refactor-change` before a refactor or
rename, `write-docs` before docs, `github-actions-security-review` before a workflow change,
`commit-and-pr` before a commit or pull request. `repo-conventions` wins where they differ, including
test order and compatibility. For `review` or `code-review` use `pre-pr-review`.

For metric names, attribute names and new configuration keys follow `.github/telemetry-names.md`.
<!-- END vended: rknightion/.github -->

## Task interface

The repository's task surface is [justfile](justfile) and [semconv.just](semconv.just). Run
`just --list` to list recipes and run `just` with stdin from `/dev/null`.

- `just setup` installs pinned `golangci-lint`, downloads Go modules, and installs `web/` npm dependencies.
- `just check` runs the non-Docker gate (`fmt-check`, `tidy-check`, `lint`, `test`, `web-check`, `vuln`).
- `just docs-check` checks page kinds, links and `docs.toml` navigation locally using `uv` and the
  `docs-check` pin in `.github/workflows/ci.yml`. It stays outside `just check` so the Go/Node
  local gate does not require `uv`; CI's `build / test` job runs the `docs-check` action alongside
  `just semconv-check`, `just build` and the `just check` recipes.
- `just semconv-check` validates `telemetry/registry` and checks `internal/telemetry/semconv` and
  `docs/telemetry.md` against the digest-pinned `otel/weaver` image (needs Docker).
- `just semconv` regenerates `internal/telemetry/semconv` and `docs/telemetry.md` after editing `telemetry/registry`.
- `just build` builds the web interface and binary into `bin/rss2torznab`.

## Rules for changes

- `just` is the task surface: `just test`, `just lint`, `just build`, `just vuln`, `just image`.
  No Makefile and no `scripts/*.sh` runner.
- Land every change by pull request. The required checks are `ci-success` and `pr-metadata-success`.
- Every GitHub Action is pinned by commit SHA and must be on the fleet allowlist.
- **Nothing private in this repository.** No tracker name, host, feed id, key, passkey, cookie,
  username, private hostname or path, private issue number, or page captured from a logged-in
  site. Fixtures are synthetic: hosts are `*.example.invalid`, keys are `PLACEHOLDERKEY`.
  `just hygiene` checks the tree against a private pattern list kept outside the repository.
- **No code sends a request to a tracker except `internal/tracker`.** Every tracker request goes
  through its gate (minimum gap, persisted block-until, backoff). Never add a crawler, a detail-page
  fetch or an API call to a tracker.
- `internal/qbit` calls the configured qBittorrent and nothing else, only to read torrents in the
  configured category, rename them and, when configured, lift their inactive-seeding limit. It never adds, stops, moves between categories or deletes one.
- The request-rate floors (feed interval at least 30 minutes, request gap at least 2 seconds) are
  enforced in code and must stay enforced.
- Site-specific values (category map, title rules, release group) live in the deployment's config
  file, never in code or examples.
- The web interface is a React app in `web/`, served by `internal/webui` from an embedded build.
  Read `DESIGN.md` and the `design-system` skill before changing it. The files listed in
  `web/design-system.lock.json` are vendored: never edit them here (`just web-check` fails); change
  the design system, then run `just design-sync`. Colour comes from tokens only.
- Every `/ui/api` route except sign-in, sign-out and the session check goes in `private()`, so it
  needs a session. Settings are an allow-list and never show a secret. The interface never triggers
  a poll or any other tracker request except a torrent download through `ServeTorrent`.
- Telemetry is schema-first. Every custom metric and attribute is defined in the Weaver registry
  in `telemetry/registry`; code uses the generated names in `internal/telemetry/semconv`, never a
  string literal. Edit the registry, run `just semconv` (needs Docker) and commit the generated
  files; CI runs `just semconv-check`. Metric attributes stay bounded enums or configured names.
- Tracker requests are traced without the URL (it carries the RSS key), without error messages
  (they can quote it) and without injecting trace context: the site must see a plain feed reader.
  `TestSpansKeepTheURLAndTraceContextFromTheSite` guards this. Never wrap the tracker client in
  otelhttp.
