#!/bin/bash
# Trusted local binaries only. No Simulator, ADB, user preferences or live device sessions.
set -euo pipefail
cd "$(dirname "$0")/../.."
umask 077
dir="$(mktemp -d)"
export SIMDECK_QA_DIR="$dir"
pids=()
stop() {
    touch "$dir"/{A,B,C,D,E}done
    local status=0
    for pid in "${pids[@]-}"; do
        if [[ -n "$pid" ]]; then wait "$pid" || status=1; fi
    done
    if [[ $status = 1 ]]; then cat "$dir"/*.log >&2; fi
    rm -rf "$dir"
    return "$status"
}
trap stop EXIT
go test -tags simdeck_e2e -c -o "$dir/server" ./internal/core
cat >"$dir/Controls" <<'STUB'
#!/bin/sh
echo ok
while IFS= read -r line; do
    printf '%s\n' "$line" >>"$SIMDECK_QA_DIR/${SIMDECK_QA_SLOT}.events"
    echo ok
done
STUB
chmod 700 "$dir/Controls"
if [[ -z "${FLEET_BIN:-}" ]]; then go build -o "$dir/simfleet" ./cmd/simfleet; fi
for slot in A B C D E; do
    SIMDECK_QA_SLOT="$slot" "$dir/server" -test.run='^TestSyntheticServer$' -test.timeout=12m > "$dir/$slot.log" 2>&1 &
    pids+=("$!")
done
for i in {1..100}; do
    if [[ -s "$dir/Aurl" && -s "$dir/Burl" && -s "$dir/Curl" && -s "$dir/Durl" && -s "$dir/Eurl" ]]; then break; fi
    sleep 0.1
done
if [[ "${WEB_ONLY:-}" != 1 ]]; then node tests/e2e/ui.cjs; fi
if [[ "${STUDIO_UI:-}" != 1 ]]; then node tests/e2e/web.cjs; fi
trap - EXIT
stop
