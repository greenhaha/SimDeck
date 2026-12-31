#!/bin/bash
# Prove a source checkout stripped of desktop code can still build Studio.
set -euo pipefail
cd "$(dirname "$0")/.."
dir="$(mktemp -d)"
trap 'rm -rf "$dir"' EXIT
mkdir "$dir/cmd" "$dir/native"
cp -R cmd/simdeck "$dir/cmd/"
cp -R internal ui go.mod go.sum studio.sh build-helpers-mac.sh "$dir/"
cp native/{Frames,Controls}.m "$dir/native/"
(
  cd "$dir"
  test ! -e cmd/desktop
  test ! -e cmd/simfleet
  test ! -e native/Info.plist
  echo 'No cmd/desktop, cmd/simfleet, window sources, .app or application icons'
  bash studio.sh --help
  build/studio/simdeck --version
  GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w" -o build/studio/simdeck.exe ./cmd/simdeck
  file build/studio/simdeck.exe
  echo 'PASS: both Studio targets built without any desktop sources'
)
