#!/bin/bash
# Project-local checks; never run a real simulator or install tools.
set -euo pipefail
cd "$(dirname "$0")/.."
umask 077
full=0
browser=0
for arg in "$@"; do
  case "$arg" in
    --full) full=1 ;;
    --browser) browser=1 ;;
    *) echo 'Usage: bash release/check.sh [--full] [--browser]' >&2; exit 2 ;;
  esac
done
if (( browser )); then
  : "${STUDIO_BIN:?Set STUDIO_BIN as described in release/README.md}"
  : "${WEBKIT_BIN:?Set WEBKIT_BIN}"
  : "${CHROMIUM_BIN:?Set CHROMIUM_BIN}"
  for bin in "$STUDIO_BIN" "$WEBKIT_BIN" "$CHROMIUM_BIN" ${FLEET_BIN:+"$FLEET_BIN"}; do
    [[ "$bin" == /* && -f "$bin" && -x "$bin" ]] || { echo 'Use absolute paths to trusted executables' >&2; exit 2; }
  done
  node -e "require.resolve('playwright-core')"
fi
echo '== SimDeck | Go, scheduler and isolated CLI link =='
go test -count=1 -p 2 ./...
node --test tests/*.cjs
bash release/test-install.sh
if (( full )); then
  echo '== SimDeck | race, static checks, standalone builds =='
  python3 release/source.py --self-test
  go mod verify
  go test -race -count=1 -p 2 ./...
  go vet ./...
  GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./...
  unformatted="$(gofmt -l cmd internal ui)"
  [[ -z "$unformatted" ]] || { printf 'gofmt needed:\n%s\n' "$unformatted" >&2; exit 1; }
  for f in ui/*.js tests/*.cjs tests/e2e/*.cjs; do node --check "$f"; done
  for f in studio.sh build-*.sh release/*.command release/*.sh tests/e2e/*.sh; do bash -n "$f"; done
  bash release/test-standalone.sh
fi
if (( browser )); then
  echo '== SimDeck | isolated Studio, Desktop routes, Viewer, Node and simfleet =='
  unset WEB_ONLY
  node tests/e2e/studio.cjs
  STUDIO_UI=1 bash tests/e2e/run.sh
  STUDIO_UI=0 bash tests/e2e/run.sh
fi
echo "PASS: SimDeck (full=$full browser=$browser); no real-device or capacity claim"
