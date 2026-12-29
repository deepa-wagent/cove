package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/tokenfunplus/cove/services/local-service/internal/appruntime"
)

// Run version probes outside the project so package manifests and local
// build plugins are not involved. Do not send any source or install an app.
type probeDir string

func (dir probeDir) run(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = string(dir)
	cmd.Env = append(cmd.Environ(), "COVE_DATA_DIR="+string(dir), "GOWORK=off")
	raw, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(raw)), err
}

func doctor(args []string, out io.Writer) error {
	flags := flag.NewFlagSet("doctor", flag.ContinueOnError)
	flags.SetOutput(out)
	language := flags.String("lang", "", "Check just one language")
	host := flags.String("host", "", "Test package compatibility with a trusted Cove.app or coveapp path")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("usage: coveapp doctor [--lang LANGUAGE] [--host COVE_APP_OR_COVEAPP]")
	}
	targets := languages
	if *language != "" {
		if err := (projectConfig{Language: *language}).validate(); err != nil {
			return err
		}
		targets = []string{*language}
	}
	root, err := os.MkdirTemp("", "cove-doctor-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(root)
	dir := probeDir(root)
	failed := false
	report := func(name string, err error) {
		if err != nil {
			fmt.Fprintf(out, "FAIL %s: %v\n", name, err)
			failed = true
		} else {
			fmt.Fprintln(out, "OK", name)
		}
	}
	fmt.Fprintln(out, "Author CLI:", appruntime.HostVersion())
	for _, lang := range targets {
		report(lang, dir.checkTools(lang))
	}
	if *host != "" {
		binary, err := filepath.Abs(*host)
		if err != nil {
			return err
		}
		if filepath.Ext(binary) == ".app" {
			binary = filepath.Join(binary, "Contents", "MacOS", "coveapp")
		}
		for _, wasm := range []bool{false, true} {
			if slices.ContainsFunc(targets, func(lang string) bool {
				return (lang == "go" || lang == "swift" || lang == "rust") == wasm
			}) {
				kind := "JavaScript"
				if wasm {
					kind = "WebAssembly"
				}
				report("target host "+kind+" package validation", dir.checkHost(binary, wasm))
			}
		}
	} else {
		fmt.Fprintln(out, "Use --host /Applications/Cove.app to check a separate installation.")
	}
	if failed {
		return errors.New("one or more checks failed")
	}
	return nil
}

// Development builds can have the same version as older releases. Probe
// the requested format with the target's own package parser instead.
func (dir probeDir) checkHost(binary string, wasm bool) error {
	files := map[string][]byte{
		"manifest.json": []byte(`{"format":"cove.browser-app/1","publisher":"personal","app":"probe","name":"Probe","version":"0.1.0","entry":"index.html","capabilities":[]}`),
		"index.html":    []byte(`<script src="/cove-sdk.js"></script>`),
	}
	if wasm {
		files["app.wasm"] = []byte("\x00asm\x01\x00\x00\x00")
	}
	pkg, err := appruntime.FromFiles(files)
	if err != nil {
		return err
	}
	raw, err := pkg.Archive()
	if err != nil {
		return err
	}
	file := filepath.Join(string(dir), "probe.coveapp")
	if err := os.WriteFile(file, raw, 0600); err != nil {
		return err
	}
	if _, err = dir.run(binary, "validate", file); err != nil {
		return errors.New("check the path and use a Cove build with support for this package format")
	}
	return nil
}

func (dir probeDir) checkTools(lang string) error {
	switch lang {
	case "java", "kotlin":
		jdk, err := dir.run("javac", "-version")
		if err != nil || !atLeast(jdk, "javac ", 21, 0) {
			return errors.New("install JDK 21 or newer and put javac on PATH")
		}
		maven, err := dir.run("mvn", "--version")
		if err != nil || !atLeast(maven, "Apache Maven ", 3, 9) || !atLeast(maven, "Java version: ", 21, 0) {
			return errors.New("install Maven 3.9 or newer and set JAVA_HOME to JDK 21 or newer")
		}
	case "go":
		tools, err := dir.run("go", "env", "GOVERSION", "GOROOT")
		_, root, _ := strings.Cut(tools, "\n")
		if err != nil || !atLeast(tools, "go", 1, 24) {
			return errors.New("install Go 1.24 or newer")
		}
		if _, err := os.Stat(filepath.Join(root, "lib", "wasm", "wasm_exec.js")); err != nil {
			return errors.New("install a complete Go distribution including lib/wasm/wasm_exec.js")
		}
	case "rust":
		lib, err := dir.run("rustc", "--print", "target-libdir", "--target", "wasm32-unknown-unknown")
		core, _ := filepath.Glob(filepath.Join(lib, "libcore-*.rlib"))
		if err != nil || len(core) == 0 {
			return errors.New("install Rust and run rustup target add wasm32-unknown-unknown")
		}
	case "swift":
		version, err := dir.run("swift", "--version")
		release := regexp.MustCompile(`swift-[0-9.]+-RELEASE`).FindString(version)
		if err != nil || !atLeast(release, "swift-", 6, 3) {
			return errors.New("install a Swift.org release toolchain for Swift 6.3 or newer")
		}
		args := []string{"sdk", "list"}
		if sdkDir := os.Getenv("SWIFT_SDKS_PATH"); sdkDir != "" {
			absolute, err := filepath.Abs(sdkDir)
			if err != nil {
				return err
			}
			args = append(args, "--swift-sdks-path", absolute)
		}
		sdks, err := dir.run("swift", args...)
		if err != nil || !slices.Contains(strings.Fields(sdks), release+"_wasm-embedded") {
			return fmt.Errorf("install the matching %s WebAssembly SDK", release)
		}
	case "python":
		info, err := dir.run("transcrypt", "-h")
		if err != nil || !strings.Contains(info, "3.9.4") {
			return errors.New("activate an environment with transcrypt==3.9.4")
		}
	case "dart":
		info, err := dir.run("dart", "--suppress-analytics", "--version")
		if err != nil || !atLeast(info, "Dart SDK version: ", 3, 3) {
			return errors.New("install Dart 3.3 or newer with dart:js_interop")
		}
	}
	return nil
}

func atLeast(output, prefix string, major, minor int) bool {
	_, tail, found := strings.Cut(output, prefix)
	var haveMajor, haveMinor int
	n, _ := fmt.Sscanf(tail, "%d.%d", &haveMajor, &haveMinor)
	return found && n > 0 && (haveMajor > major || haveMajor == major && haveMinor >= minor)
}
