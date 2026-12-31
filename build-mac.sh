#!/bin/bash
set -eu
cd "$(dirname "$0")"
export MACOSX_DEPLOYMENT_TARGET=14.0
out="${1:-build}"
app="$out/SimDeck.app"
bin="$app/Contents/MacOS"
res="$app/Contents/Resources"
mkdir -p "$bin" "$res"
cp native/Info.plist "$app/Contents/"
cp native/SimDeck.icns THIRD-PARTY.txt "$res/"
mkdir -p "$out/objects"
for arch in arm64 amd64; do
    GOOS=darwin GOARCH="$arch" CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w" -o "$out/objects/simfleet-$arch" ./cmd/simfleet
    cpu="$arch"
    if [ "$arch" = amd64 ]; then cpu=x86_64; fi
    GOOS=darwin GOARCH="$arch" CGO_ENABLED=1 CC="clang -arch $cpu" \
      go build -trimpath -buildvcs=false -ldflags="-s -w" -o "$out/objects/SimDeck-$arch" ./cmd/desktop
done
xcrun lipo -create "$out/objects/simfleet-arm64" "$out/objects/simfleet-amd64" -output "$out/simfleet"
codesign --force --sign - "$out/simfleet"
codesign --verify --strict "$out/simfleet"
xcrun lipo -create "$out/objects/SimDeck-arm64" "$out/objects/SimDeck-amd64" -output "$bin/SimDeck"
bash build-helpers-mac.sh "$bin"
codesign --force --sign - "$app"
codesign --verify --deep --strict --verbose=2 "$app"
echo "Built: $app"
