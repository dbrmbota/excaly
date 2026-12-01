# Print the available recipes.
default:
    @just --list

# Build the static excaly binary into ./excaly.
build:
    CGO_ENABLED=0 go build -o excaly ./cmd/excaly

# Run the Go test suite with the race detector.
test-go:
    go test -race ./...

# Run all test suites.
test: test-go

# Run Go config verification, linting, and vulnerability scanning.
lint-go:
    golangci-lint config verify
    golangci-lint run ./...
    go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...

# Run all lint and static checks.
lint: lint-go

# Run all quality gates and verify the binary compiles.
check: lint test build

# Remove the built binary. Never touches web/dist/.gitkeep.
clean:
    rm -f excaly
