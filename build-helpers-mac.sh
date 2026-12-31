#!/bin/bash
# Only the optional iOS adapters. No window code or WebKit.
set -eu
cd "$(dirname "$0")"
export MACOSX_DEPLOYMENT_TARGET=14.0
bin="${1:?Specify output directory}"
mkdir -p "$bin"
xcrun clang -arch arm64 -arch x86_64 -O2 -fobjc-arc -framework Foundation -framework IOSurface \
   -framework CoreImage -framework ImageIO -framework CoreGraphics native/Frames.m -o "$bin/Frames"
xcrun clang -arch arm64 -arch x86_64 -O2 -fobjc-arc -framework Foundation native/Controls.m -o "$bin/Controls"
codesign --force --sign - "$bin/Controls"
codesign --force --sign - "$bin/Frames"
