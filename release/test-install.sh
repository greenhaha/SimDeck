#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
export HOME="$tmp/test user"
mkdir -p "$tmp/Studio test" "$HOME"
cp install-cli.sh "$tmp/Studio test/"
cd "$tmp/Studio test"
if bash install-cli.sh 2>/dev/null; then exit 1; fi
printf '#!/bin/sh\necho simdeck-test\n' >simdeck
touch Frames Controls
chmod +x simdeck Frames Controls
dest="$HOME/.local/bin/simdeck"
bash install-cli.sh >/dev/null
bash install-cli.sh >/dev/null
test "$("$dest")" = simdeck-test
bash install-cli.sh --uninstall >/dev/null
test ! -L "$dest"
echo original >"$dest"
if bash install-cli.sh 2>/dev/null; then exit 1; fi
if bash install-cli.sh --uninstall 2>/dev/null; then exit 1; fi
test "$(cat "$dest")" = original
rm "$dest"
ln -s /nonexistent "$dest"
if bash install-cli.sh 2>/dev/null; then exit 1; fi
if bash install-cli.sh --uninstall 2>/dev/null; then exit 1; fi
test "$(readlink "$dest")" = /nonexistent
echo 'PASS: CLI link in private HOME, incomplete helper, spaces, repeat, uninstall, unrelated files and broken links'
