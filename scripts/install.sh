#!/usr/bin/env sh
# Build the sekawan CLI into ./bin. Requires Go 1.24 or newer.
set -eu
cd "$(dirname "$0")/.."

if ! command -v go >/dev/null 2>&1; then
  echo "Go is not installed. Install it from https://go.dev/dl/ and run this script again." >&2
  exit 1
fi

echo "Using $(go version)"
go mod download
mkdir -p bin
CGO_ENABLED=0 go build -trimpath -o bin/sekawan ./cmd/sekawan
./bin/sekawan version
echo "Installed: $(pwd)/bin/sekawan"
