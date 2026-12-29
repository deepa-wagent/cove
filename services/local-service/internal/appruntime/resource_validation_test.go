package appruntime

import (
	"encoding/binary"
	"strings"
	"testing"
)

// Each function has the same sequence of i32 local groups and an empty body.
func wasmWithLocals(functions int, groups ...uint64) []byte {
	block := func(dst, data []byte) []byte {
		return append(binary.AppendUvarint(dst, uint64(len(data))), data...)
	}
	body := binary.AppendUvarint(nil, uint64(len(groups)))
	for _, n := range groups {
		body = append(binary.AppendUvarint(body, n), 0x7f)
	}
	body = append(body, 0x0b)
	types := binary.AppendUvarint(nil, uint64(functions))
	code := binary.AppendUvarint(nil, uint64(functions))
	for range functions {
		types = append(types, 0)
		code = block(code, body)
	}
	module := []byte("\x00asm\x01\x00\x00\x00\x01\x04\x01\x60\x00\x00")
	module = block(append(module, 3), types)
	return block(append(module, 10), code)
}

func TestWasmLocalBudgets(t *testing.T) {
	files := testPackage(t).Files
	files["app.wasm"] = wasmWithLocals(2, 1, 128)
	if _, err := FromFiles(files); err != nil {
		t.Fatal(err)
	}
	const perModule = maxWasmPackageLocals / maxWasmFunctionLocals
	for _, tc := range []struct {
		name   string
		module []byte
	}{
		{"function", wasmWithLocals(1, maxWasmFunctionLocals+1)},
		{"multiple groups", wasmWithLocals(1, maxWasmFunctionLocals, 1)},
		{"multiple functions", wasmWithLocals(perModule+1, maxWasmFunctionLocals)},
	} {
		files["app.wasm"] = tc.module
		if _, err := FromFiles(files); err == nil || !strings.Contains(err.Error(), "too many WebAssembly locals") {
			t.Errorf("%s: expected local limit error, got %v", tc.name, err)
		}
	}
	files["app.wasm"] = wasmWithLocals(perModule, maxWasmFunctionLocals)
	files["second.WASM"] = wasmWithLocals(1, maxWasmFunctionLocals)
	if _, err := FromFiles(files); err == nil || !strings.Contains(err.Error(), "too many WebAssembly locals") {
		t.Fatalf("expected a shared local limit across modules, got %v", err)
	}
}

func TestWasmBudgetBoundaries(t *testing.T) {
	// One type, one function and one code entry consume the remaining budget.
	budget := wasmBudget{locals: maxWasmPackageLocals - maxWasmFunctionLocals, entries: maxWasmSectionEntries - 3}
	if err := budget.checkModule(wasmWithLocals(1, maxWasmFunctionLocals)); err != nil {
		t.Fatal(err)
	}
	if err := budget.checkModule(wasmWithLocals(1)); err == nil || !strings.Contains(err.Error(), "section entries") {
		t.Fatalf("expected shared section entry limit, got %v", err)
	}
	// A typed reference carries a heap type before the next local group.
	var refs wasmBudget
	if err := refs.checkLocals(wasmBytes{2, 1, 0x63, 0x70, 2, 0x7f, 0x0b}); err != nil || refs.locals != 3 {
		t.Fatalf("typed reference displaced the next group: %d locals, %v", refs.locals, err)
	}
}

func TestWasmLimitsRejectMalformedFraming(t *testing.T) {
	for _, section := range []string{
		"\x0a\x80",                     // truncated section size
		"\x0a\x80\x80\x80\x80\x80\x00", // overlong section size
		"\x0a\x80\x80\x80\x80\x10",     // section size exceeds uint32
		"\x0a\x05\x01",                 // section runs past end
		"\x03\x01\x02",                 // missing function entries
		"\x0a\x02\x01\x05",             // missing body
		"\x0a\x03\x01\x01\x01",         // missing local group
		"\x0a\x05\x01\x03\x01\x80\x80", // truncated local count
		"\x0a\x05\x01\x03\x01\x01\x63", // missing heap type
	} {
		var budget wasmBudget
		if err := budget.checkModule([]byte("\x00asm\x01\x00\x00\x00" + section)); err == nil {
			t.Errorf("accepted malformed section %x", section)
		}
	}
}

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

func TestScriptResourcesAreCheckedByPathOnly(t *testing.T) {
	files := testPackage(t).Files
	files["index.html"] = []byte(`
	  <script src="app.js"></script>
	  <script src="bridge.js"></script>
	  <script type="module" src="assets/chunk-421a.mjs"></script>`)
	files["app.js"] = []byte{}
	files["bridge.js"] = []byte(" \n")
	files["assets/chunk-421a.mjs"] = []byte(`export const example = 'import("./optional.js")';`)
	if _, err := FromFiles(files); err != nil {
		t.Fatalf("empty scripts and arbitrary module names should be valid: %v", err)
	}

	// Script contents can include documentation or optional dynamic imports.
	files["app.js"] = []byte(`const example = 'loader.wasm("app.wasm")';`)
	if _, err := FromFiles(files); err != nil {
		t.Fatalf("JavaScript text was treated as a required resource: %v", err)
	}
	delete(files, "assets/chunk-421a.mjs")
	if _, err := FromFiles(files); err == nil || !strings.Contains(err.Error(), "assets/chunk-421a.mjs") {
		t.Fatalf("expected the missing script path, got %v", err)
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
