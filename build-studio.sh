#!/bin/bash
# Independent release build. No .app, desktop icons, WebView2, or simfleet.
set -euo pipefail
cd "$(dirname "$0")"
out="${1:-build}"
target="${2:-macos}"
case "$target" in
  macos)
    bin="$out/SimDeck-Studio-macOS"
    export MACOSX_DEPLOYMENT_TARGET=14.0
    mkdir -p "$bin" "$out/objects"
    for arch in arm64 amd64; do
      cpu="$arch"
      if [[ "$arch" = amd64 ]]; then cpu=x86_64; fi
      GOOS=darwin GOARCH="$arch" CGO_ENABLED=1 CC="clang -arch $cpu" \
        go build -trimpath -buildvcs=false -ldflags="-s -w" -o "$out/objects/studio-$arch" ./cmd/simdeck
    done
    xcrun lipo -create "$out/objects/studio-arm64" "$out/objects/studio-amd64" -output "$bin/simdeck"
    codesign --force --sign - "$bin/simdeck"
    codesign --verify --strict --all-architectures "$bin/simdeck"
    bash build-helpers-mac.sh "$bin"
    cp release/Studio.command release/install-cli.sh "$bin/"
    ;;
  windows)
    bin="$out/SimDeck-Studio-Windows-x64"
    mkdir -p "$bin"
    GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w" -o "$bin/simdeck.exe" ./cmd/simdeck
    cp release/Studio.cmd "$bin/"
    ;;
  *)
    echo "Usage: bash build-studio.sh [output] [macos|windows]" >&2
    exit 2
    ;;
esac
bash release/copy-docs.sh "$bin"
cp docs/studio.zh-CN.md "$bin/Web架构与使用说明.md"
echo "Built: $bin"
