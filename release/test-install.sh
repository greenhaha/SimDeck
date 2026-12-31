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
[[ "$(LC_ALL=C bash install-cli.sh)" == "Command link: $dest"* ]]
[[ "$(LC_ALL= LC_MESSAGES=zh_CN.UTF-8 bash install-cli.sh)" == "命令链接：$dest"* ]]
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
