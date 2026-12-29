package main

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/tokenfunplus/cove/services/local-service/internal/appruntime"
	"golang.org/x/sys/unix"
)

//go:embed templates
var templates embed.FS

var languages = []string{"java", "kotlin", "go", "swift", "python", "rust", "dart"}

type projectConfig struct {
	Language string `json:"language"`
}

func (p projectConfig) validate() error {
	if !slices.Contains(languages, p.Language) {
		return fmt.Errorf("choose a supported language: %s", strings.Join(languages, ", "))
	}
	return nil
}

func initProject(dir, language string, out io.Writer) error {
	config := projectConfig{Language: language}
	if err := config.validate(); err != nil {
		return err
	}
	name := filepath.Base(filepath.Clean(dir))
	if !regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`).MatchString(name) {
		return errors.New("use a project directory name of up to 64 lowercase letters, digits and hyphens, starting with a letter")
	}
	if err := os.Mkdir(dir, 0755); err != nil {
		return err
	}
	write := func(file string, data []byte) error {
		target := filepath.Join(dir, filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0644)
	}
	copyTemplate := func(source, dest string) error {
		data, err := templates.ReadFile(source)
		if err != nil {
			return err
		}
		return write(dest, data)
	}
	for _, part := range []string{"web", language} {
		base := "templates/" + part
		err := fs.WalkDir(templates, base, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || entry.Name() == "compile.sh" {
				return err
			}
			dest := strings.TrimPrefix(path, base+"/")
			if part == "web" {
				dest = "web/" + dest
			}
			return copyTemplate(path, strings.TrimSuffix(dest, ".tmpl"))
		})
		if err != nil {
			return err
		}
	}
	if language == "swift" || language == "rust" {
		if err := copyTemplate("templates/wasm.js", "wasm.js"); err != nil {
			return err
		}
	}
	manifest := appruntime.Manifest{
		Format: appruntime.Format, Publisher: "personal", App: name, Name: name,
		Version: "0.1.0", Entry: "index.html", Capabilities: []string{},
	}
	for file, value := range map[string]any{"cove-project.json": config, "web/manifest.json": manifest} {
		data, err := json.MarshalIndent(value, "", "  ")
		if err != nil {
			return err
		}
		if err := write(file, append(data, '\n')); err != nil {
			return err
		}
	}
	if err := write(".gitignore", []byte("/dist/\n/.cove-build*\n/target/\n/.build/\n/__pycache__/\n/.dart_tool/\n")); err != nil {
		return err
	}
	_, err := fmt.Fprintf(out, "Created %s project in %s. Run coveapp build %q to compile it.\n", language, dir, dir)
	return err
}

// Only the explicit build command runs developer tools. Preview, import and
// pack operate on the validated output directory and never build source.
func buildProject(dir string, out io.Writer) error {
	root, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(root, "cove-project.json"))
	if err != nil {
		return err
	}
	var config projectConfig
	if err = json.Unmarshal(data, &config); err != nil {
		return fmt.Errorf("cove-project.json: %w", err)
	}
	if err = config.validate(); err != nil {
		return err
	}
	script, err := templates.ReadFile("templates/" + config.Language + "/compile.sh")
	if err != nil {
		return err
	}
	// Compilers can share project-local output such as Maven's target.
	// Hold the directory lock through publication of both dist and its digest.
	project, err := os.Open(root)
	if err != nil {
		return err
	}
	defer project.Close()
	if err := unix.Flock(int(project.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		if errors.Is(err, unix.EWOULDBLOCK) {
			return errors.New("another build is running in this project. Retry when it finishes")
		}
		return fmt.Errorf("lock project for build: %w", err)
	}
	stage, err := os.MkdirTemp(root, ".cove-build-")
	if err != nil {
		return err
	}
	// A failed rollback can leave the user's last good build in staging.
	// Never remove that backup if the previous dist could not be restored.
	defer func() {
		if _, err := os.Lstat(filepath.Join(stage, "previous")); os.IsNotExist(err) {
			_ = os.RemoveAll(stage)
		}
	}()
	output := filepath.Join(stage, "dist")
	if err = os.Mkdir(output, 0755); err != nil {
		return err
	}
	cmd := exec.Command("/bin/sh", "-eu", "-c", string(script), "coveapp-build", output)
	cmd.Dir, cmd.Stdout, cmd.Stderr = root, out, out
	if err = cmd.Run(); err != nil {
		return fmt.Errorf("%s compilation failed: %w", config.Language, err)
	}
	if err := annotateOutput(root, output, config.Language); err != nil {
		return err
	}
	// CopyFS rejects collisions with compiler output. LoadDirectory rejects
	// symlinks, oversize packages, invalid manifests and unsupported assets.
	if err = os.CopyFS(output, os.DirFS(filepath.Join(root, "web"))); err != nil {
		return fmt.Errorf("copy web assets: %w", err)
	}
	pkg, err := appruntime.LoadDirectory(output)
	if err != nil {
		return err
	}
	if err = publishBuild(root, stage, pkg.Digest()); err != nil {
		return err
	}
	for _, warning := range pkg.Warnings {
		fmt.Fprintln(out, "Warning: "+warning)
	}
	_, err = fmt.Fprintf(out, "Built %s app in %s (%d resources).\n", config.Language, filepath.Join(dir, "dist"), len(pkg.Files))
	return err
}

// Replace only an untouched previous build, and keep it until the new output
// passes installation validation. Sources and tool caches stay outside dist.
func publishBuild(root, stage, digest string) error {
	dist := filepath.Join(root, "dist")
	record := filepath.Join(root, ".cove-build")
	backup := filepath.Join(stage, "previous")
	if err := os.WriteFile(filepath.Join(stage, "digest"), []byte(digest), 0600); err != nil {
		return err
	}
	_, err := os.Lstat(dist)
	hadPrevious := err == nil
	if hadPrevious {
		last, readErr := os.ReadFile(record)
		old, loadErr := appruntime.LoadDirectory(dist)
		if readErr != nil || loadErr != nil || old.Digest() != string(last) {
			return errors.New("dist contains files outside the previous build. Move it aside before rebuilding")
		}
		if err := os.Rename(dist, backup); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	restore := func(cause error) error {
		if hadPrevious {
			if restoreErr := os.Rename(backup, dist); restoreErr != nil {
				return errors.Join(cause, fmt.Errorf("previous build retained in %s: %w", backup, restoreErr))
			}
		}
		return cause
	}
	output := filepath.Join(stage, "dist")
	if err := os.Rename(output, dist); err != nil {
		return restore(err)
	}
	if err := os.Rename(filepath.Join(stage, "digest"), record); err != nil {
		if undoErr := os.Rename(dist, output); undoErr != nil {
			return errors.Join(err, undoErr)
		}
		return restore(err)
	}
	return os.RemoveAll(backup)
}
