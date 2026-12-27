# Task surface for rss2torznab. Run `just --list` for the recipes.

set shell := ["bash", "-euo", "pipefail", "-c"]

import 'semconv.just'

tools_dir := justfile_directory() + "/.tools"
# renovate: datasource=go depName=github.com/golangci/golangci-lint/v2
golangci_lint_version := "v2.16.0"
# renovate: datasource=go depName=golang.org/x/vuln
govulncheck_version := "v1.11.0"
golangci_lint_dir := tools_dir + "/golangci-lint-" + golangci_lint_version

default:
    @just --list </dev/null

# Install pinned tools and download Go and web dependencies
setup: _install-golangci-lint _web-install
    go mod download

# Format Go files and justfiles in place
[group('dev')]
fmt:
    gofmt -w .
    just --fmt </dev/null
    just --fmt --justfile semconv.just </dev/null

# Run the tests with the race detector
[group('check')]
test:
    CGO_ENABLED=1 go test -race ./...

# Fail if any Go file or justfile is not formatted
[group('check')]
fmt-check:
    test -z "$(gofmt -l .)" || (gofmt -l . && exit 1)
    just --fmt --check </dev/null
    just --fmt --justfile semconv.just --check </dev/null

# Fail if go.mod or go.sum would change under go mod tidy
[group('check')]
tidy-check:
    go mod tidy -diff

[private]
_install-golangci-lint:
    mkdir -p {{ golangci_lint_dir }}
    test -x {{ golangci_lint_dir }}/golangci-lint || GOBIN={{ golangci_lint_dir }} go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@{{ golangci_lint_version }}

# Run golangci-lint
[group('check')]
lint: _install-golangci-lint
    {{ golangci_lint_dir }}/golangci-lint run ./...

# Run govulncheck
[group('check')]
vuln:
    go run golang.org/x/vuln/cmd/govulncheck@{{ govulncheck_version }} ./...

# Run the CI docs check (page kinds, links and docs.toml navigation) using the pin in .github/workflows/ci.yml
[group('check')]
[no-exit-message]
docs-check:
    #!/usr/bin/env bash
    set -euo pipefail
    pin="$(sed -nE "s|^[[:space:]]*(-[[:space:]]*)?uses:[[:space:]]*['\"]?rknightion/[.]github/[.]github/actions/docs-check@([0-9A-Za-z._-]+).*|\2|p" .github/workflows/ci.yml | head -n1 || true)"
    if [ -z "$pin" ]; then
        echo "docs-check: no docs-check pin found in .github/workflows/ci.yml" >&2
        exit 1
    fi
    (
        cache_dir="${UV_CACHE_DIR:-}"
        for name in "${!UV_@}"; do unset "$name"; done
        if [ -n "$cache_dir" ]; then export UV_CACHE_DIR="$cache_dir"; fi
        exec uv run --no-config --quiet "https://raw.githubusercontent.com/rknightion/.github/${pin}/.github/actions/docs-check/docs_check.py"
    )

# Run the local check suite (run `just semconv-check` with Docker and `just docs-check` with uv separately)
[group('check')]
check: fmt-check tidy-check lint test web-check vuln

_web-install:
    cd web && npm ci --ignore-scripts --no-audit --no-fund

# Build the web interface into internal/webui/dist, which the binary embeds
web-build: _web-install
    cd web && npm run build

# Check the web interface: vendored design files unedited, types, tests
web-check: _web-install
    node web/vendor-design.mjs --check
    cd web && npm run typecheck && npm test

# Serve the web interface with live reload; RSS2TORZNAB_DEV names the server it talks to
web-dev: _web-install
    cd web && npm run dev

# Copy the design system again from a checkout of it
design-sync path="../design-system":
    node web/vendor-design.mjs {{ path }}

# Build the binary into bin/, web interface included
build: web-build
    CGO_ENABLED=0 go build -trimpath -o bin/rss2torznab ./cmd/rss2torznab

# Build the container image for the local platform
image tag="rss2torznab:dev":
    docker buildx build --load -t {{ tag }} .

# Fail if the tree holds a private pattern. HYGIENE_PATTERNS names a file of extended regular
# expressions (one per line); HYGIENE_SECRETS optionally names a KEY=value file whose values must not
# appear. Both files live outside this repository. Matches are listed by file name only.
hygiene:
    #!/usr/bin/env bash
    set -euo pipefail
    if [ -z "${HYGIENE_PATTERNS:-}" ]; then echo "hygiene: skipped (HYGIENE_PATTERNS not set)"; exit 0; fi
    fail=0
    if git ls-files -z -co --exclude-standard | xargs -0 grep -l -i -E -f "$HYGIENE_PATTERNS" -- 2>/dev/null; then fail=1; fi
    if [ -n "${HYGIENE_SECRETS:-}" ]; then
      values=$(mktemp); trap 'rm -f "$values"' EXIT
      grep -v '^#' "$HYGIENE_SECRETS" | cut -d= -f2- | grep -v '^$' > "$values" || true
      if git ls-files -z -co --exclude-standard | xargs -0 grep -l -F -f "$values" -- 2>/dev/null; then fail=1; fi
    fi
    if [ "$fail" -ne 0 ]; then echo "hygiene: FAILED (files listed above)"; exit 1; fi
    echo "hygiene: clean"
