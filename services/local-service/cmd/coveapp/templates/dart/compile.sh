#!/bin/sh
if ! command -v dart >/dev/null 2>&1; then
    echo "Install the Dart SDK and put dart on PATH to build this app." >&2
    exit 1
fi

dart --suppress-analytics compile js --csp --no-source-maps -O2 -o "$1/app.js" main.dart
rm -f "$1/app.js.deps"

# SDK installs include this notice. Some tool managers expose only a shim.
bin=$(command -v dart)
bin=$(realpath "$bin" 2>/dev/null || printf '%s' "$bin")
sdk=$(dirname "$bin")/..
if [ -f "$sdk/lib/core/core.dart" ] && [ -f "$sdk/LICENSE" ]; then
    cp "$sdk/LICENSE" "$1/dart-license.txt"
else
    echo "Include the Dart SDK license when distributing this app." >&2
fi
