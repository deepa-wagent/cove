package appruntime

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/tetratelabs/wazero"
	"golang.org/x/net/html"
)

func (pkg *Package) validateResources() error {
	var budget wasmBudget
	for name, raw := range pkg.Files {
		if !supportedResource(name) {
			return fmt.Errorf("unsupported app resource type %q", name)
		}
		switch strings.ToLower(path.Ext(name)) {
		case ".html":
			if err := pkg.validateHTML(name, raw); err != nil {
				return err
			}
		case ".wasm":
			if err := budget.checkModule(raw); err != nil {
				return fmt.Errorf("invalid WebAssembly module %q: %w", name, err)
			}
			pkg.HasWasm = true
		}
	}
	// The generated loaders import these files dynamically instead of
	// referencing them in HTML. Detect incomplete copies of compiled apps.
	loader := pkg.Files["app.js"]
	if bytes.Contains(loader, []byte(`.wasm("app.wasm")`)) && len(pkg.Files["app.wasm"]) == 0 {
		return fmt.Errorf("app.js requires a packaged app.wasm; rebuild the app")
	}
	if bytes.Contains(loader, []byte(`new URL("./python/main.js", document.baseURI)`)) && len(pkg.Files["python/main.js"]) == 0 {
		return fmt.Errorf("app.js requires a packaged python/main.js; rebuild the app")
	}
	if !pkg.HasWasm {
		return nil
	}

	// Decode and type-check the entire module, including function bodies. Never
	// instantiate modules, link imports or run start functions in the host.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	runtime := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfigInterpreter().WithDebugInfoEnabled(false))
	defer runtime.Close(ctx)
	for name, raw := range pkg.Files {
		if !strings.EqualFold(path.Ext(name), ".wasm") {
			continue
		}
		module, err := runtime.CompileModule(ctx, raw)
		if err != nil {
			return fmt.Errorf("invalid or unsupported WebAssembly module %q; rebuild the app", name)
		}
		if err := module.Close(ctx); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("WebAssembly validation: %w", err)
		}
	}
	return nil
}

// Check static dependencies against the packaged snapshot. The tokenizer
// skips comments and text inside inline scripts and decodes HTML entities.
func (pkg *Package) validateHTML(name string, raw []byte) error {
	tokens := html.NewTokenizer(bytes.NewReader(raw))
	for {
		switch tokens.Next() {
		case html.ErrorToken:
			if tokens.Err() == io.EOF {
				return nil
			}
			return fmt.Errorf("%s: %w", name, tokens.Err())
		case html.StartTagToken, html.SelfClosingTagToken:
		default:
			continue
		}
		tag := tokens.Token()
		if tag.Data != "script" && tag.Data != "link" {
			continue
		}
		var ref, rel string
		for _, attr := range tag.Attr {
			if (tag.Data == "script" && attr.Key == "src") || (tag.Data == "link" && attr.Key == "href") {
				ref = strings.TrimSpace(attr.Val)
			}
			if attr.Key == "rel" {
				rel = strings.ToLower(attr.Val)
			}
		}
		if ref == "" {
			continue
		}
		u, err := url.Parse(ref)
		if err != nil {
			return fmt.Errorf("%s has an invalid %s URL", name, tag.Data)
		}
		if u.Host != "" || u.Scheme == "http" || u.Scheme == "https" || strings.HasPrefix(ref, "//") {
			return fmt.Errorf("%s loads remote code or styles; bundle dependencies locally instead of using a CDN", name)
		}
		if tag.Data == "link" && !slices.Contains(strings.Fields(rel), "stylesheet") {
			continue
		}
		if tag.Data == "script" && u.Path == "/cove-sdk.js" && !u.IsAbs() {
			continue
		}
		file := path.Join(path.Dir(name), u.Path)
		if content, ok := pkg.Files[file]; !ok || u.IsAbs() || path.IsAbs(u.Path) ||
			((file == "bridge.js" || file == "app.js") && len(bytes.TrimSpace(content)) == 0) {
			return fmt.Errorf("%s references missing local %s %q; build the project and package its dist directory", name, tag.Data, u.Path)
		}
	}
}
