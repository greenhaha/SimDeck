#!/bin/bash
# Offline checks for a trusted local build. Never opens the desktop app.
set -euo pipefail
root="$(cd "${1:-build}" && pwd -P)"
app="$root/SimDeck.app"
plist="$app/Contents/Info.plist"
plutil -lint "$plist"
value() { plutil -extract "$1" raw -o - "$plist"; }
check() {
    local got
    got="$(value "$1")"
    echo "$1=$got"
    [[ "$got" = "$2" ]] || { echo "Expected $2" >&2; exit 1; }
}
check CFBundleIdentifier local.simdeck.desktop
check CFBundleShortVersionString 3.5.0
check CFBundleVersion 15
check CFBundleExecutable SimDeck
check LSMinimumSystemVersion 14.0
test -s "$app/Contents/Resources/THIRD-PARTY.txt"
test -s "$app/Contents/Resources/SimDeck.icns"
for bin in "$app"/Contents/MacOS/{SimDeck,Controls,Frames} "$root/simfleet"; do
    test -x "$bin"
    archs="$(xcrun lipo -archs "$bin")"
    printf '%s: %s\n' "$(basename "$bin")" "$archs"
    [[ "$archs" = "arm64 x86_64" || "$archs" = "x86_64 arm64" ]]
    codesign --verify --strict --all-architectures "$bin"
done
codesign --verify --strict --deep --all-architectures "$app"
help="$("$root/simfleet" -h 2>&1)"
for flag in -node -suite -checkpoint -retry -watch -count; do grep -q -- "$flag " <<<"$help"; done
echo 'PASS: package integrity, architectures and CLI help (not a notarization check)'
