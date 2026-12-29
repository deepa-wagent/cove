#!/bin/sh
output=$1
version=$(swift --version | sed -n 's/.*(swift-\([0-9.]*\)-RELEASE).*/\1/p')
if [ -z "$version" ]; then
    echo "Use the swift.org release toolchain and its matching Swift SDK for WebAssembly." >&2
    exit 1
fi
set -- --swift-sdk "swift-${version}-RELEASE_wasm-embedded" -c release
if [ -n "${SWIFT_SDKS_PATH:-}" ]; then
    set -- "$@" --swift-sdks-path "$SWIFT_SDKS_PATH"
fi
swift build "$@"
cp "$(swift build "$@" --show-bin-path)/App.wasm" "$output/app.wasm"
cp wasm.js "$output/app.js"
