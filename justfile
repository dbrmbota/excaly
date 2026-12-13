# Print the available recipes.
default:
    @just --list

# Build the frontend assets into web/dist.
build-web:
    pnpm --dir web build

# Build the static excaly binary into ./excaly after building the web assets.
build: build-web
    CGO_ENABLED=0 go build -o excaly ./cmd/excaly

# Run the Go test suite with the race detector.
test-go:
    go test -race ./...

# Run the web test suite once.
test-web:
    pnpm --dir web test

# Run all test suites.
test: test-go test-web

# Download the Chromium browser used by the Playwright E2E suite.
install-e2e:
    pnpm --dir e2e exec playwright install chromium

# Build ./excaly and run the real-binary Playwright E2E suite against it.
test-e2e: build
    pnpm --dir e2e test

# Run Go config verification, linting, and vulnerability scanning.
lint-go:
    golangci-lint config verify
    golangci-lint run ./...
    go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...

# Run web linting and strict type checking.
lint-web:
    pnpm --dir web lint
    pnpm --dir web typecheck

# Run e2e linting and strict type checking.
lint-e2e:
    pnpm --dir e2e lint
    pnpm --dir e2e typecheck

# Run all lint and static checks.
lint: lint-go lint-web lint-e2e

# Run all quality gates and verify the binary compiles.
check: lint test build

# Start the Vite dev server alone for frontend work.
dev-web:
    pnpm --dir web dev

# Start excaly for FILE and the Vite dev server with HMR, stopping both on exit.
dev file:
    #!/usr/bin/env bash
    set -euo pipefail
    trap 'kill 0' EXIT
    api_port="${EXCALY_DEV_API_PORT:-3001}"
    web_port="${EXCALY_DEV_WEB_PORT:-5173}"
    echo "Dev UI: http://127.0.0.1:${web_port}/?token=<token from API URL below>"
    go run ./cmd/excaly open "{{file}}" --port "$api_port" --no-open --dev &
    EXCALY_API_TARGET="http://127.0.0.1:${api_port}" pnpm --dir web dev --host 127.0.0.1 --port "$web_port" &
    wait

# Remove the built binary and generated web assets. Keeps web/dist/.gitkeep.
clean:
    rm -rf dist
    rm -f excaly
    find web/dist -mindepth 1 ! -name '.gitkeep' -delete
    rm -rf e2e/playwright-report e2e/test-results
