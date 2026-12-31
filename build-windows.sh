#!/bin/bash
# Cross-compile on macOS (or another Unix host with Bash and Go).
set -eu
cd "$(dirname "$0")"
out="${1:-build}/SimDeck-Windows-x64"
mkdir -p "$out"
go run github.com/akavel/rsrc@v0.10.2 -arch amd64 -ico native/SimDeck.ico -o cmd/desktop/resource_windows_amd64.syso
trap 'rm cmd/desktop/resource_windows_amd64.syso' EXIT
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -buildvcs=false -trimpath -ldflags="-s -w -H windowsgui" -o "$out/SimDeck.exe" ./cmd/desktop
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -buildvcs=false -trimpath -ldflags="-s -w" -o "$out/simfleet.exe" ./cmd/simfleet
bash release/copy-docs.sh "$out"
echo "Built: $out/SimDeck.exe"
