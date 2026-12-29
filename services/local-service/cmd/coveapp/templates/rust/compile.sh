#!/bin/sh
if ! command -v rustc >/dev/null 2>&1; then
    echo "Install Rust and run rustup target add wasm32-unknown-unknown to build this app." >&2
    exit 1
fi

rustc --edition=2021 --crate-type=cdylib --target wasm32-unknown-unknown \
    -C opt-level=s -C strip=symbols -C panic=abort app.rs -o "$1/app.wasm"
cp wasm.js "$1/app.js"

# Keep the toolchain's complete notice as inert text.
notice="$(rustc --print sysroot)/share/doc/rust/COPYRIGHT-library.html"
if [ -f "$notice" ]; then
    cp "$notice" "$1/rust-notices.txt"
else
    echo "Include the Rust standard library notices when distributing this app." >&2
fi
