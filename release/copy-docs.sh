#!/bin/bash
# Keep the same offline help and relative links in both build paths.
set -eu
cd "$(dirname "$0")/.."
out="$1"
while IFS= read -r doc || [[ -n "$doc" ]]; do
  mkdir -p "$(dirname "$out/$doc")"
  cp "$doc" "$out/$doc"
done < release/docs.txt
