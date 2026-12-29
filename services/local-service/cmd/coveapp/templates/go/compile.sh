#!/bin/sh
if ! command -v go >/dev/null 2>&1; then
    echo "Install Go 1.24 or newer and put go on PATH to build this app." >&2
    exit 1
fi
export GOOS=js GOARCH=wasm GOWORK=off
go build -trimpath -ldflags="-s -w" -o "$1/app.wasm" .
root=$(go env GOROOT)
cp "$root/lib/wasm/wasm_exec.js" "$1/app.js"
cp "$root/LICENSE" "$1/go-license.txt"
cat >> "$1/app.js" <<'JS'

;(async () => {
  const go = new Go();
  // wasm_exec.js resolves go.run even when a panic terminates the program.
  go.exit = code => CoveBridge.fatal("Go exited with status " + code + ". Reopen the app.");
  const bytes = await CoveBridge.wasm("app.wasm");
  const { instance } = await WebAssembly.instantiate(bytes, go.importObject);
  await go.run(instance);
})().catch(error => CoveBridge.fatal(error.message || "The Go app failed."));
JS
