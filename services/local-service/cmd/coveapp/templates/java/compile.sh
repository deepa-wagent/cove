#!/bin/sh
if ! command -v mvn >/dev/null 2>&1; then
    echo "Install JDK 21 and Maven 3.9 and put mvn on PATH to build this app." >&2
    exit 1
fi

mvn -B -q clean process-classes
# Keep TeaVM's main function private to the compiled app.
{
    printf '(function () {\n'
    cat target/javascript/app.js
    printf '\nmain();\n})();\n'
} > "$1/app.js"
