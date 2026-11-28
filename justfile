# Print the available recipes.
default:
    @just --list

# Build the static excaly binary into ./excaly.
build:
    CGO_ENABLED=0 go build -o excaly ./cmd/excaly

# Run the Go test suite.
test:
    go test ./...

# Fail on unformatted Go files, then run go vet.
lint:
    @if [ -n "$(gofmt -l .)" ]; then gofmt -l . >&2; exit 1; fi
    go vet ./...

# Run all quality gates and verify the binary compiles.
check: lint test build

# Remove the built binary. Never touches web/dist/.gitkeep.
clean:
    rm -f excaly
