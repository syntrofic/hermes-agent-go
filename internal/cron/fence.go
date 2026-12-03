package cron

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

const (
	EmptyPayloadError  = "Job must have a prompt, a script, or skills. Empty jobs are not allowed."
	NotRunnableError   = "Job is paused/disabled; resume it before running."
	NoAgentNeedsScript = "no_agent is only valid with an executable script. Provide --script, or omit --no-agent so an agent can run the prompt."
)

func MonitorExclusiveError() error {
	return fmt.Errorf("monitor_script and monitor_url are mutually exclusive")
}

func MonitorNoAgentError() error {
	return fmt.Errorf("monitor_script/monitor_url are only valid with an agent run (omit no_agent)")
}

func GraceMinutesCronOnlyError() error {
	return fmt.Errorf("grace_minutes is only valid for cron jobs, not interval or once")
}

func AmbiguousJobError(ref string, ids []string) error {
	return fmt.Errorf("Job name '%s' is ambiguous — matches %d jobs: %s. Use the job ID instead.", ref, len(ids), strings.Join(ids, ", "))
}

func JobNotFoundToolError(ref string) error {
	return fmt.Errorf("Job with ID or name '%s' not found. Use cronjob(action='list') to inspect jobs.", ref)
}

func JobNotFoundError(ref string) error {
	return fmt.Errorf("Job not found: %s", ref)
}

// ScriptError typography matches official _script_error: typography is always
// "Scripts must be relative to {display}/scripts/" even when a missing file
// triggered the check.
func ScriptError(path, reason string) error {
	display := strings.TrimRight(home.Display(), "/")
	return fmt.Errorf("Invalid cron script path %q: %s. Scripts must be relative to %s/scripts/", path, reason, display)
}

func InvalidWorkdirError(path, reason string) error {
	return fmt.Errorf("Invalid workdir %q: %s", path, reason)
}

// ValidateScriptPath is official validate_script_path: must be a relative path
// under $HERMES_HOME/scripts/. Absolute paths, ~, Windows drives, and
// traversal are refused. When requireExists is true (CLI/tool create), the
// file must already exist as a regular file.
func ValidateScriptPath(hermesHome, script string, requireExists bool) error {
	raw := strings.TrimSpace(script)
	if raw == "" {
		return ScriptError(script, "empty path")
	}
	if strings.ContainsRune(raw, 0) {
		return ScriptError(script, "path contains a NUL byte")
	}
	if strings.ContainsAny(raw, `/\`) && (strings.Contains(raw, "\n") || strings.Contains(raw, "\r")) {
		return ScriptError(script, "path contains a newline")
	}
	cleaned := strings.TrimSpace(raw)
	if looksAbsolute(cleaned) {
		return ScriptError(script, "absolute paths are not allowed")
	}
	if strings.HasPrefix(cleaned, "~") {
		return ScriptError(script, "home-directory shortcuts (~) are not allowed")
	}
	if isWindowsDrive(cleaned) {
		return ScriptError(script, "Windows drive-letter paths are not allowed")
	}
	unified := filepath.ToSlash(cleaned)
	if strings.Contains(unified, "..") {
		return ScriptError(script, "parent-directory traversal is not allowed")
	}
	norm := filepath.Clean(unified)
	if strings.HasPrefix(norm, "..") || strings.Contains(filepath.ToSlash(norm), "/../") {
		return ScriptError(script, "parent-directory traversal is not allowed")
	}
	if requireExists {
		abs := filepath.Join(hermesHome, "scripts", filepath.FromSlash(unified))
		if err := requireRegularFile(abs, script); err != nil {
			return err
		}
	}
	return nil
}

func requireRegularFile(abs, typographyPath string) error {
	fi, err := evalRegular(abs)
	if err != nil {
		return ScriptError(typographyPath, "script file does not exist")
	}
	if fi != "file" {
		return ScriptError(typographyPath, "script path is not a regular file")
	}
	return nil
}

func looksAbsolute(p string) bool {
	if filepath.IsAbs(p) {
		return true
	}
	s := filepath.ToSlash(p)
	return strings.HasPrefix(s, "/")
}

func isWindowsDrive(p string) bool {
	if len(p) < 2 {
		return false
	}
	return unicode.IsLetter(rune(p[0])) && p[1] == ':'
}

// ValidateWorkdir is official validate_workdir: existing absolute directory
// (after ~ expansion). Relative paths are rejected. Exist-check follows the
// real path so a dangling symlink is not accepted.
func ValidateWorkdir(path string) (string, error) {
	raw := strings.TrimSpace(path)
	if raw == "" {
		return "", InvalidWorkdirError(path, "empty path")
	}
	if strings.ContainsRune(raw, 0) {
		return "", InvalidWorkdirError(path, "path contains a NUL byte")
	}
	expanded := expandUser(raw)
	if !filepath.IsAbs(expanded) && !strings.HasPrefix(filepath.ToSlash(expanded), "/") {
		return "", InvalidWorkdirError(path, "must be an absolute path")
	}
	kind, err := evalDir(expanded)
	if err != nil {
		return "", InvalidWorkdirError(path, "directory does not exist")
	}
	if kind != "dir" {
		return "", InvalidWorkdirError(path, "path is not a directory")
	}
	abs, err := filepath.Abs(expanded)
	if err != nil {
		return "", InvalidWorkdirError(path, "directory does not exist")
	}
	return abs, nil
}

func expandUser(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		homeDir, err := userHome()
		if err != nil || homeDir == "" {
			return p
		}
		if p == "~" {
			return homeDir
		}
		return filepath.Join(homeDir, p[2:])
	}
	return p
}

func userHome() (string, error) {
	return os.UserHomeDir()
}

func evalRegular(path string) (string, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if fi.Mode().IsRegular() {
		return "file", nil
	}
	return "other", nil
}

func evalDir(path string) (string, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if fi.IsDir() {
		return "dir", nil
	}
	return "other", nil
}
