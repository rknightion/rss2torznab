# Loop: rss2torznab
tier: guarded
gate: just check && just semconv-check
ci-required: ci-success, pr-metadata-success
grafana-stack: none
tracker: github
landing: pr

Public repository: no tracker name, host, feed id, key, passkey, cookie, username, private
hostname or path, private issue number, or page captured from a logged-in site in any tracked
file, issue, pull request or comment. Fixtures are synthetic (`*.example.invalid`,
`PLACEHOLDERKEY`). Run `just` with stdin from `/dev/null`.

The tracker working model is `~/repos/agent-docs/docs/github-tracker.md` (maintainers only).

## Queue

- The queue is open issues labelled `ready` (`gh issue list --state open --label ready`).
- A charter selects among ready issues by kind, area, repo-local labels and priority (`p1` to `p3`).
  Never queue a `needs-triage` or `needs-owner` issue, or a Renovate Dependency Dashboard issue.
- Only the root writes issues and labels, using `gh`. A lane returns the status and AC ticks it wants.
- Name issues as `#N`.

## Credentials

- None held by the loop. No recipe is confirm-gated.
- `internal/tracker` is the only package that sends requests to a tracker. Never wrap the tracker
  client in `otelhttp`, never inject trace context, and never record URLs or error messages that
  carry the RSS key (`TestSpansKeepTheURLAndTraceContextFromTheSite` guards this).

## Traps

- **Rate floors are enforced in code**: feed poll interval >= 30 minutes and minimum request gap >= 2
  seconds. Never weaken or bypass them, and never add a crawler, detail-page fetch, or API call to
  a tracker.
- **Telemetry is schema-first**: edit `telemetry/registry/*.yaml`, run `just semconv` (needs Docker),
  and commit regenerated `internal/telemetry/semconv/` and `docs/telemetry.md`. Code uses constants
  from `internal/telemetry/semconv`, never string literals. Keep `semconv.just` digest-pinned;
  `just semconv-check` runs in CI.
- **Web UI vendored files**: files listed in `web/design-system.lock.json` are vendored from the
  design system and must not be edited locally (`just web-check` fails). Note that `just web-build`
  (and `just build`) runs `vite build` with `emptyOutDir: true`, which deletes
  `internal/webui/dist/.gitkeep` in a working tree; restore `.gitkeep` before committing if you run
  `just build` locally.
- **Privacy and hygiene**: run `python3 .github/privacy/sweep --staged` before committing; CI runs
  the `privacy-sweep` job on pull requests. Keep `codex/` and `docs/superpowers/` ignored in
  `.gitignore`.
- **Workflow PRs**: any PR that changes `.github/workflows/` or `.github/actions/` must carry
  `Task: none, <reason>` (and optional `Refs #N`) with no `Closes #N` keyword.

## Mutexes

- Single-owner wiring/contract files per run: `justfile`, `semconv.just`, `go.mod`, `go.sum`,
  `telemetry/registry/`, `internal/telemetry/semconv/`, `docs/telemetry.md`, `.github/workflows/`,
  `web/design-system.lock.json`.
- Package ownership: `internal/tracker` (with `internal/ratelimit`), `internal/store`,
  `internal/torznab`, `internal/poller`, `internal/qbit`, `internal/catalogue`, `internal/normalise`,
  `internal/webui` + `web/`.
