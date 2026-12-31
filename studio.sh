#!/bin/bash
# Run Studio from a source checkout without building the desktop or installing a service.
set -eu
cd "$(dirname "$0")"
export MACOSX_DEPLOYMENT_TARGET=14.0
# Include the target in cgo's build cache key, even after a local go test.
export CGO_CFLAGS="${CGO_CFLAGS:--O2 -g} -mmacosx-version-min=$MACOSX_DEPLOYMENT_TARGET"
export CGO_LDFLAGS="${CGO_LDFLAGS:--O2 -g} -mmacosx-version-min=$MACOSX_DEPLOYMENT_TARGET"
bin=build/studio
mkdir -p "$bin"
if [[ ! -x "$bin/Frames" || ! -x "$bin/Controls" || native/Frames.m -nt "$bin/Frames" || native/Controls.m -nt "$bin/Controls" || build-helpers-mac.sh -nt "$bin/Frames" ]]; then
  bash build-helpers-mac.sh "$bin"
fi
go build -trimpath -buildvcs=false -o "$bin/simdeck" ./cmd/simdeck
exec "$bin/simdeck" studio "$@"
