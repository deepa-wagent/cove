#!/bin/sh
if ! command -v transcrypt >/dev/null 2>&1; then
    echo "Install transcrypt==3.9.4 in an active Python environment to build this app." >&2
    exit 1
fi

# Transcrypt emits ES modules. Keep compiler metadata and local paths out of the package.
transcrypt -b -n -od "$1/python" main.py
rm -f "$1/python/main.project"
# The standalone license command prints its notice and exits without compiling.
transcrypt -l | sed -n '/^Copyright [0-9]/,/^limitations under the License/p' > "$1/transcrypt-license.txt"
if [ ! -s "$1/transcrypt-license.txt" ]; then
    rm -f "$1/transcrypt-license.txt"
    echo "Include the Transcrypt runtime notice when distributing this app." >&2
fi
cat > "$1/app.js" <<'JS'
// A classic script in the opaque sandbox has no base URL for relative imports.
import(new URL("./python/main.js", document.baseURI).href)
  .catch(error => globalThis.CoveBridge.fatal(error?.message || "The Python app failed."));
JS
