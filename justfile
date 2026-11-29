# Task surface for rss2torznab. Run `just --list` for the recipes.

set shell := ["bash", "-euo", "pipefail", "-c"]

tools_dir := justfile_directory() + "/.tools"
# renovate: datasource=go depName=github.com/golangci/golangci-lint/v2
golangci_lint_version := "v2.15.0"
# renovate: datasource=go depName=golang.org/x/vuln
govulncheck_version := "v1.10.0"
golangci_lint_dir := tools_dir + "/golangci-lint-" + golangci_lint_version
# renovate: datasource=docker depName=otel/weaver
weaver_version := "v0.28.0@sha256:5857bb81d8cc7ed608cdcae37c4b459eb020f21dd4acade35f7933cd6762fbcc"
weaver := "docker run --rm -u $(id -u):$(id -g) -e HOME=/tmp -v " + justfile_directory() + ":/src -w /src/telemetry otel/weaver:" + weaver_version

default:
    @just --list

# Run the tests with the race detector
test:
    CGO_ENABLED=1 go test -race ./...

# Fail if any Go file is not gofmt-formatted
fmt-check:
    test -z "$(gofmt -l .)" || (gofmt -l . && exit 1)

# Fail if go.mod or go.sum would change under go mod tidy
tidy-check:
    go mod tidy -diff

_install-golangci-lint:
    mkdir -p {{ golangci_lint_dir }}
    test -x {{ golangci_lint_dir }}/golangci-lint || GOBIN={{ golangci_lint_dir }} go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@{{ golangci_lint_version }}

# Run golangci-lint
lint: _install-golangci-lint
    {{ golangci_lint_dir }}/golangci-lint run ./...

# Run govulncheck
vuln:
    go run golang.org/x/vuln/cmd/govulncheck@{{ govulncheck_version }} ./...

# Check the telemetry registry and regenerate internal/telemetry/semconv and docs/telemetry.md
semconv:
    {{ weaver }} registry check -r registry
    {{ weaver }} registry generate -r registry -t templates go /src/internal/telemetry/semconv
    {{ weaver }} registry generate -r registry -t templates markdown /src/docs
    gofmt -w internal/telemetry/semconv

# Fail if the telemetry registry is invalid or the generated code or docs are stale
semconv-check:
    #!/usr/bin/env bash
    set -euo pipefail
    out={{ tools_dir }}/semconv-check
    rm -rf "$out" && mkdir -p "$out"
    {{ weaver }} registry check -r registry
    {{ weaver }} registry generate -r registry -t templates go /src/.tools/semconv-check/go
    {{ weaver }} registry generate -r registry -t templates markdown /src/.tools/semconv-check/markdown
    gofmt -w "$out/go"
    diff -r internal/telemetry/semconv "$out/go"
    diff docs/telemetry.md "$out/markdown/telemetry.md"
    echo "semconv: generated files are current"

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
