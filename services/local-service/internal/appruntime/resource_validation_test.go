package appruntime

import (
	"strings"
	"testing"
)

func TestHTMLResourceValidation(t *testing.T) {
	files := testPackage(t).Files
	files["nested/page.html"] = []byte(`
	  <!-- <script src="missing.js"></script> -->
	  <script src="/cove-sdk.js?v=1"></script>
	  <SCRIPT type="module" SRC="../assets/a%20b.js?version=1#part"></SCRIPT>
	  <script>let markup = '<script src="missing.js">';</script>
	  <link href='style.css' rel='alternate stylesheet'>`)
	files["assets/a b.js"] = []byte("// code")
	files["nested/style.css"] = []byte("body {}")
	files["recording.mp3"] = []byte("packaged audio")
	if _, err := FromFiles(files); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{
		`<script src='./bridge.js'></script>`,
		`<script src=../app.js></script>`,
		`<script src='/app.js'></script>`,
		`<script src='https://example.invalid/app.js'></script>`,
		`<link href="//example.invalid/app.css" rel="stylesheet">`,
		`<link href="missing.css" rel="stylesheet">`,
	} {
		files["nested/page.html"] = []byte(text)
		if _, err := FromFiles(files); err == nil {
			t.Errorf("accepted %s", text)
		}
	}
}

func TestDynamicLoaderResources(t *testing.T) {
	files := testPackage(t).Files
	for file, script := range map[string]string{
		"app.wasm":       `CoveBridge.wasm("app.wasm")`,
		"python/main.js": `import(new URL("./python/main.js", document.baseURI).href)`,
	} {
		files["app.js"] = []byte(script)
		if _, err := FromFiles(files); err == nil || !strings.Contains(err.Error(), file) {
			t.Fatalf("expected missing %q, got %v", file, err)
		}
	}
}

func TestWasmValidationChecksFunctionBodyWithoutRunningStart(t *testing.T) {
	// A start function containing unreachable traps if it is ever executed.
	const start = "\x00asm\x01\x00\x00\x00" +
		"\x01\x04\x01\x60\x00\x00" +
		"\x03\x02\x01\x00" +
		"\x08\x01\x00" +
		"\x0a\x05\x01\x03\x00"
	files := testPackage(t).Files
	files["app.wasm"] = []byte(start + "\x00\x0b")
	if _, err := FromFiles(files); err != nil {
		t.Fatal(err)
	}
	// A truncated module and an i32.add with no operands both have a valid
	// header. The second also has well-formed section lengths.
	for _, module := range []string{start[:20], start + "\x6a\x0b"} {
		files["app.wasm"] = []byte(module)
		if _, err := FromFiles(files); err == nil || !strings.Contains(err.Error(), "WebAssembly") {
			t.Errorf("invalid Wasm accepted: %v", err)
		}
	}
}
