package main

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tokenfunplus/cove/services/local-service/internal/appruntime"
	"golang.org/x/sys/unix"
)

func TestLanguageProjects(t *testing.T) {
	for lang, entry := range map[string]string{
		"java": "src/main/java/App.java", "kotlin": "src/main/kotlin/App.kt",
		"go": "main.go", "swift": "Sources/App.swift", "python": "main.py",
		"rust": "app.rs", "dart": "main.dart",
	} {
		t.Run(lang, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "local-query")
			args := []string{"init", dir, "--lang", lang}
			if err := run(args, io.Discard); err != nil {
				t.Fatal(err)
			}
			for _, file := range []string{entry, "web/manifest.json", "web/index.html", "web/bridge.js", "cove-project.json"} {
				if raw, err := os.ReadFile(filepath.Join(dir, file)); err != nil || len(raw) == 0 {
					t.Fatalf("missing %s: %v", file, err)
				}
			}
			script, err := templates.ReadFile("templates/" + lang + "/compile.sh")
			if err != nil {
				t.Fatal(err)
			}
			if err = exec.Command("/bin/sh", "-n", "-c", string(script)).Run(); err != nil {
				t.Fatal(err)
			}
			if err = run(args, io.Discard); err == nil {
				t.Fatal("overwrote an existing project")
			}
			if err = run([]string{"validate", dir}, io.Discard); err == nil {
				t.Fatal("source project accepted as an installable package")
			}
		})
	}
}

func TestLanguageBuildPreservesPreviousOutput(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "go-starter")
	if err := run([]string{"init", "--lang", "go", dir}, io.Discard); err != nil {
		t.Fatal(err)
	}
	dist := filepath.Join(dir, "dist")
	build := func() error { return run([]string{"build", dir}, io.Discard) }
	// Stub just the compiler. Staging, manifest validation and packing use
	// the same paths as real builds without needing the seven toolchains.
	bin := t.TempDir()
	write := func(file, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TEST_GO_ROOT", bin)
	write(filepath.Join(bin, "go"), `#!/bin/sh
if [ "$1" = "env" ]; then echo "$TEST_GO_ROOT"; exit; fi
while [ "$#" -gt 0 ] && [ "$1" != "-o" ]; do shift; done
printf '\000asm\001\000\000\000' > "$2"
`)
	write(filepath.Join(bin, "lib/wasm/wasm_exec.js"), "// runtime")
	write(filepath.Join(bin, "LICENSE"), "notice")
	write(filepath.Join(dir, "web/old.txt"), "obsolete")
	// A second process must not touch shared compiler output or publish dist
	// while the first owns the project. Closing its descriptor releases it.
	other, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.Flock(int(other.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		other.Close()
		t.Fatal(err)
	}
	err = build()
	other.Close()
	if err == nil || !strings.Contains(err.Error(), "another build") {
		t.Fatalf("expected a competing build to be rejected: %v", err)
	}
	if _, err := os.Stat(dist); !os.IsNotExist(err) {
		t.Fatalf("competing build changed dist: %v", err)
	}
	if err := build(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "web/old.txt")); err != nil {
		t.Fatal(err)
	}
	if err := build(); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(dir, "demo.coveapp")
	if err := run([]string{"pack", dist, archive}, io.Discard); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := appruntime.ReadArchive(raw)
	if err != nil || !pkg.HasWasm || pkg.Manifest.App != "go-starter" || len(pkg.Files) != 6 || pkg.Files["old.txt"] != nil {
		t.Fatalf("bad installable output: %v", err)
	}
	write(filepath.Join(dir, "web/invalid.jar"), "invalid")
	if err = build(); err == nil {
		t.Fatal("invalid asset accepted")
	}
	if previous, err := appruntime.LoadDirectory(dist); err != nil || previous.Digest() != pkg.Digest() {
		t.Fatalf("previous build changed: %v", err)
	}
	if err := os.Remove(filepath.Join(dir, "web/invalid.jar")); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(dist, "app.js"), "manual edit")
	if err = build(); err == nil || !strings.Contains(err.Error(), "previous build") {
		t.Fatalf("expected a local edit conflict: %v", err)
	}
	if raw, err := os.ReadFile(filepath.Join(dist, "app.js")); err != nil || !bytes.Equal(raw, []byte("manual edit")) {
		t.Fatal("manual edits lost")
	}
}

func TestUnknownProjectLanguage(t *testing.T) {
	root := t.TempDir()
	if err := run([]string{"init", filepath.Join(root, "demo"), "--lang", "unknown"}, io.Discard); err == nil {
		t.Fatal("created an unsupported project")
	}
	if err := os.WriteFile(filepath.Join(root, "cove-project.json"), []byte(`{"language":"../go"}`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"build", root}, io.Discard); err == nil || !strings.Contains(err.Error(), "supported language") {
		t.Fatalf("accepted invalid build target: %v", err)
	}
}

func TestCannotPackUnbuiltWebDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "demo")
	if err := initProject(dir, "go", io.Discard); err != nil {
		t.Fatal(err)
	}
	web := filepath.Join(dir, "web")
	for _, args := range [][]string{{"validate", web}, {"pack", web, filepath.Join(dir, "bad.coveapp")}} {
		if err := run(args, io.Discard); err == nil || !strings.Contains(err.Error(), "app.js") {
			t.Errorf("unbuilt web directory accepted by %s: %v", args[0], err)
		}
	}
	if err := os.WriteFile(filepath.Join(web, "app.js"), []byte("// code"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(web, "bridge.js")); err != nil {
		t.Fatal(err)
	}
	if _, err := appruntime.LoadDirectory(web); err == nil || !strings.Contains(err.Error(), "bridge.js") {
		t.Fatalf("missing bridge accepted: %v", err)
	}
}

func TestLanguageUsageWarnings(t *testing.T) {
	for lang, source := range map[string]string{
		"java":   "Cove.generate(input)",
		"kotlin": "Cove.generate(input, Cove::finish)",
		"go":     "cove.Generate(input, cove.Finish)",
		"swift":  "Cove.generate(input, done: Cove.finish)",
		"python": "cove.generate_async(text)",
		"rust":   "cove::generate_with_role(&input, &role, cove::finish)",
		"dart":   "cove.callAsync('ai.generate', [text])",
	} {
		t.Run(lang, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "demo")
			if err := initProject(dir, lang, io.Discard); err != nil {
				t.Fatal(err)
			}
			if methods := bindingUsage(dir, lang); len(methods) != 0 {
				t.Fatalf("unused helper triggered warning: %v", methods)
			}
			web := filepath.Join(dir, "web")
			if err := os.WriteFile(filepath.Join(web, "app.js"), []byte("// compiled"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "demo"+sourceExtensions[lang]), []byte(source), 0600); err != nil {
				t.Fatal(err)
			}
			if err := annotateOutput(dir, web, lang); err != nil {
				t.Fatal(err)
			}
			pkg, err := appruntime.LoadDirectory(web)
			if err != nil {
				t.Fatal(err)
			}
			if len(pkg.Warnings) != 1 || !strings.Contains(pkg.Warnings[0], "capability ai.generate") {
				t.Fatalf("missing warning: %v", pkg.Warnings)
			}
			if bytes.Contains(pkg.Files["app.js"], []byte(source)) {
				t.Fatal("source copied into output")
			}
			archive, err := pkg.Archive()
			if err != nil {
				t.Fatal(err)
			}
			packed, err := appruntime.ReadArchive(archive)
			if err != nil || len(packed.Warnings) != 1 {
				t.Fatalf("missing warning after packing: %v", err)
			}
			pkg.Files["manifest.json"] = bytes.Replace(pkg.Files["manifest.json"], []byte("[]"), []byte(`["ai.generate"]`), 1)
			declared, err := appruntime.FromFiles(pkg.Files)
			if err != nil || len(declared.Warnings) != 0 {
				t.Fatalf("unexpected warning with declared permission: %v", err)
			}
		})
	}
}

func TestPublishBuildRollsBackOnDigestFailure(t *testing.T) {
	root := t.TempDir()
	stage, err := os.MkdirTemp(root, ".cove-build-")
	if err != nil {
		t.Fatal(err)
	}
	// An existing directory cannot be replaced with a digest file.
	for _, dir := range []string{filepath.Join(root, ".cove-build"), filepath.Join(stage, "dist")} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := publishBuild(root, stage, "digest"); err == nil {
		t.Fatal("invalid digest destination accepted")
	}
	if _, err := os.Stat(filepath.Join(root, "dist")); !os.IsNotExist(err) {
		t.Fatalf("untracked build left behind after failure: %v", err)
	}
}
