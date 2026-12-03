package config

import (
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

//go:embed cli-config.yaml.example
var cliConfigExample []byte

// SeedConfigFile is seed_config_file: copy the shipped example into a missing config.yaml.
func SeedConfigFile(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	// Upstream copies mtime via shutil.copy2 when the example is a real file;
	// an embed has no source mtime, so a regular write is the portable equivalent.
	return os.WriteFile(path, cliConfigExample, 0o644)
}

// ResolveEditor is the EDITOR / VISUAL / PATH fallback used by `hermes config edit`.
// POSIX prefers EDITOR, then VISUAL, then nano, vim, vi, code, notepad.
func ResolveEditor() string {
	if e := os.Getenv("EDITOR"); e != "" {
		return e
	}
	if e := os.Getenv("VISUAL"); e != "" {
		return e
	}
	candidates := []string{"nano", "vim", "vi", "code", "notepad"}
	if runtime.GOOS == "windows" {
		candidates = []string{"notepad", "code", "vim", "vi", "nano"}
	}
	for _, c := range candidates {
		if p, err := exec.LookPath(c); err == nil {
			return p
		}
	}
	return ""
}

// EditOpens describes the non-editor stdout of `hermes config edit`.
func EditCreatedLine(path string) string { return fmt.Sprintf("Created %s\n", path) }
func EditOpeningLine(path, editor string) string {
	return fmt.Sprintf("Opening %s in %s...\n", path, editor)
}
func EditNoEditorLines(path string) string {
	return fmt.Sprintf("No editor found. Config file is at:\n  %s\n", path)
}
