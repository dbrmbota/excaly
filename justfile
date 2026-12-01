# Print the available recipes.
default:
    @just --list

# Build the static excaly binary into ./excaly.
build:
    CGO_ENABLED=0 go build -o excaly ./cmd/excaly

# Run the Go test suite with the race detector.
test:
    go test -race ./...

# Run golangci-lint and govulncheck.
lint:
    golangci-lint run ./...
    go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...

# Run all quality gates and verify the binary compiles.
check: lint test build

# Remove the built binary. Never touches web/dist/.gitkeep.
clean:
    rm -f excaly
