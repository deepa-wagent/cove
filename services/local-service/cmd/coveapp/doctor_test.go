package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDoctorChecksCompilerAndTargetParser(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	writeTool := func(name, contents string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+contents+"\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := run([]string{"doctor", "--lang", "unknown"}, io.Discard); err == nil {
		t.Fatal("accepted unsupported language")
	}
	if err := run([]string{"doctor", "--lang", "go"}, io.Discard); err == nil {
		t.Fatal("accepted missing compiler")
	}
	root := filepath.Join(bin, "lib/wasm")
	if err := os.MkdirAll(root, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "wasm_exec.js"), []byte("// runtime"), 0600); err != nil {
		t.Fatal(err)
	}
	writeTool("go", "echo go1.23.4; echo \"$PATH\"")
	if err := run([]string{"doctor", "--lang", "go"}, io.Discard); err == nil {
		t.Fatal("accepted outdated compiler")
	}
	writeTool("go", "echo go1.24.0; echo \"$PATH\"")
	args := []string{"doctor", "--lang", "go", "--host", filepath.Join(bin, "coveapp")}
	writeTool("coveapp", "exit 1")
	var report bytes.Buffer
	if err := run(args, &report); err == nil || !strings.Contains(report.String(), "FAIL target host WebAssembly") {
		t.Fatalf("expected an incompatible target: %v %s", err, report.String())
	}
	writeTool("coveapp", `[ "$1" = validate ] && [ -s "$2" ]`)
	report.Reset()
	if err := run(args, &report); err != nil || !strings.Contains(report.String(), "OK target host WebAssembly") {
		t.Fatalf("%v %s", err, report.String())
	}
}

func TestDoctorRequiresSwiftToolsVersionEvenWithMatchingSDK(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	const tool = `#!/bin/sh
case "$1" in
  --version) echo "Swift version $RELEASE (swift-$RELEASE-RELEASE)" ;;
  sdk) echo "swift-$RELEASE-RELEASE_wasm-embedded" ;;
  *) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "swift"), []byte(tool), 0755); err != nil {
		t.Fatal(err)
	}
	dir := probeDir(t.TempDir())
	t.Setenv("RELEASE", "6.2.3")
	if err := dir.checkTools("swift"); err == nil || !strings.Contains(err.Error(), "6.3") {
		t.Fatalf("expected the minimum Swift version: %v", err)
	}
	t.Setenv("RELEASE", "6.3")
	if err := dir.checkTools("swift"); err != nil {
		t.Fatal(err)
	}
}
