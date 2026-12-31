#!/bin/bash
# Rehearse bundle swaps only in private staging. Never touch /Applications or user preferences.
set -euo pipefail
[[ $# = 2 ]] || { echo "Usage: $0 path/to/3.4/SimDeck.app path/to/3.5/SimDeck.app" >&2; exit 2; }
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
stage="$tmp/install.noindex"
mkdir "$stage"
app="$stage/SimDeck.app"
check() {
    local plist="$app/Contents/Info.plist"
    codesign --verify --strict --deep --all-architectures "$app"
    [[ "$(plutil -extract CFBundleIdentifier raw -o - "$plist")" = local.simdeck.desktop ]]
    [[ "$(plutil -extract CFBundleShortVersionString raw -o - "$plist")" = "$1" ]]
    [[ "$(plutil -extract CFBundleVersion raw -o - "$plist")" = "$2" ]]
    echo "Verified staged $1 ($2)"
}
ditto "$1" "$app"
check 3.4.0 14
mv "$app" "$stage/previous"
ditto "$2" "$app"
check 3.5.0 15
mv "$app" "$stage/current"
mv "$stage/previous" "$app"
check 3.4.0 14
echo 'PASS: offline bundle swap only'
