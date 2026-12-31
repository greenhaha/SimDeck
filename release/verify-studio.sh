#!/bin/bash
# Run only against trusted artifacts from this checkout. Does not open Studio.
set -euo pipefail
root="$(cd "${1:-build}" && pwd -P)"
mac="$root/SimDeck-Studio-macOS"
win="$root/SimDeck-Studio-Windows-x64"
cd "$(dirname "$0")/.."
for dir in "$mac" "$win"; do
  test -z "$(find "$dir" \( -name '*.app' -o -iname '*webview*' -o -name 'SimDeck.exe' \) -print)"
  while IFS= read -r doc || [[ -n "$doc" ]]; do
    cmp "$doc" "$dir/$doc"
  done < release/docs.txt
  cmp docs/studio.zh-CN.md "$dir/Web架构与使用说明.md"
done
cmp release/Studio.cmd "$win/Studio.cmd"
cmp release/Studio.command "$mac/Studio.command"
test -x "$mac/Studio.command"
cmp release/install-cli.sh "$mac/install-cli.sh"
"$mac/simdeck" node --help 2>&1 | grep -- 'device' >/dev/null
bash release/test-install.sh
for bin in "$mac"/{simdeck,Controls,Frames}; do
  test -x "$bin"
  archs="$(xcrun lipo -archs "$bin")"
  [[ "$archs" = "arm64 x86_64" || "$archs" = "x86_64 arm64" ]]
  codesign --verify --strict --all-architectures "$bin"
  libs="$(xcrun otool -arch all -L "$bin")"
  if grep -E 'AppKit.framework|WebKit.framework' <<<"$libs"; then exit 1; fi
  echo "$(basename "$bin"): Universal, signature OK, no direct AppKit/WebKit link"
done
[[ "$("$mac/simdeck" --version)" = 'SimDeck 3.5.0-preview.1' ]]
"$mac/simdeck" studio --help 2>&1 | grep -q -- 'no-open'
file "$win/simdeck.exe" | grep -E 'PE32\+.*x86-64'
for os in darwin windows; do
  if [[ "$os" = darwin ]]; then
    deps="$(GOOS=darwin CGO_ENABLED=1 go list -deps ./cmd/simdeck)"
  else
    deps="$(GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go list -deps ./cmd/simdeck)"
  fi
  if grep -E 'simdeck/cmd/desktop|go-webview2|go-winloader' <<<"$deps"; then exit 1; fi
  echo "$os: Studio build graph independent of desktop"
done
echo 'PASS: Studio package, CLI, helpers and dependencies (not a Windows runtime or notarization check)'
