package main

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// The compiler can erase SDK names or move them into a binary. Preserve a
// short, fixed-vocabulary comment in app.js so the normal author warnings
// work on archives too. This is advisory. Only the host authorizes requests.
var bindingCall = regexp.MustCompile(`(?i)\b(?:cove|CoveBridge)\s*(?:\.|::)\s*(?:` +
	`(generate(?:_?with_?role|_?async|_?local)?|open_?file|save_?file|generate_?image|speak)\b` +
	`|call(?:_?async|_?detailed)?\s*\(\s*["'](ai\.generate(?:Local)?|files\.(?:open|save)|images\.generate|speech\.speak)["'])`)

var sourceExtensions = map[string]string{
	"java": ".java", "kotlin": ".kt", "go": ".go", "python": ".py",
	"swift": ".swift", "dart": ".dart", "rust": ".rs",
}

func bindingUsage(root, lang string) []string {
	seen := map[string]bool{}
	// Ignore dependencies, build artifacts, the supplied bindings themselves,
	// and files outside this project's source language. Never follow symlinks.
	_ = filepath.WalkDir(root, func(filename string, d fs.DirEntry, err error) error {
		if err != nil || filename == root {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if strings.HasPrefix(name, ".") || slices.Contains([]string{"dist", "target", "web", "vendor", "node_modules", "test", "tests"}, name) {
				return fs.SkipDir
			}
			return nil
		}
		ext := sourceExtensions[lang]
		if !d.Type().IsRegular() || filepath.Ext(name) != ext || strings.EqualFold(name, "cove"+ext) || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() > 2<<20 {
			return nil
		}
		raw, err := os.ReadFile(filename)
		if err != nil {
			return nil
		}
		for line := range bytes.Lines(raw) {
			line = bytes.TrimSpace(line)
			if bytes.HasPrefix(line, []byte("//")) || bytes.HasPrefix(line, []byte("#")) {
				continue
			}
			for _, match := range bindingCall.FindAllSubmatch(line, -1) {
				method := string(match[2])
				switch strings.ReplaceAll(strings.ToLower(string(match[1])), "_", "") {
				case "openfile":
					method = "files.open"
				case "savefile":
					method = "files.save"
				case "generateimage":
					method = "images.generate"
				case "speak":
					method = "speech.speak"
				case "":
					if method == "ai.generateLocal" {
						method = "ai.generate"
					}
				default:
					method = "ai.generate"
				}
				seen["cove."+method] = true
			}
		}
		return nil
	})
	var methods []string
	for method := range seen {
		methods = append(methods, method)
	}
	slices.Sort(methods)
	return methods
}

func annotateOutput(root, output, lang string) error {
	script := filepath.Join(output, "app.js")
	info, err := os.Lstat(script)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return errors.New("compiler produced no app.js")
	}
	methods := bindingUsage(root, lang)
	if len(methods) == 0 {
		return nil
	}
	f, err := os.OpenFile(script, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_, err = io.WriteString(f, "\n// Cove binding calls: "+strings.Join(methods, ", ")+"\n")
	return errors.Join(err, f.Close())
}
