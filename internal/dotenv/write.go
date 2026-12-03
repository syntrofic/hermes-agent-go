package dotenv

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
)

var NameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ParseFile reads and parses a .env file; missing/unreadable → empty map.
func ParseFile(path string) map[string]string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return map[string]string{}
	}
	return Parse(DecodeBytes(raw))
}

func readSanitized(path string) ([]string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	text := DecodeBytes(raw)
	if text == "" {
		return []string{}, nil
	}
	return SanitizeLines(splitKeep(text)), nil
}

func splitKeep(text string) []string {
	var lines []string
	start := 0
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			lines = append(lines, text[start:i+1])
			start = i + 1
		}
	}
	if start < len(text) {
		lines = append(lines, text[start:])
	}
	return lines
}

// WriteLines atomically replaces path with lines. New files are 0600; existing
// files keep their mode when preserveMode is true (Hermes _write_env_lines).
func WriteLines(path string, lines []string, preserveMode bool) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	var origMode os.FileMode
	hasMode := false
	if preserveMode {
		if st, err := os.Stat(path); err == nil {
			origMode = st.Mode().Perm()
			hasMode = true
		}
	}
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".env_*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() {
		_ = os.Remove(tmp)
	}()
	for _, line := range lines {
		if _, err := f.WriteString(line); err != nil {
			f.Close()
			return err
		}
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	if hasMode {
		_ = os.Chmod(path, origMode)
	} else {
		_ = os.Chmod(path, 0o600)
	}
	return nil
}

// Save sets key=value in path, creating the file if needed.
func Save(path, key, value string) error {
	var lines []string
	if _, err := os.Stat(path); err == nil {
		var e error
		lines, e = readSanitized(path)
		if e != nil {
			return e
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	entry := FormatAssignment(key, value)
	found := false
	for i, line := range lines {
		if LineDefinesKey(line, key) {
			lines[i] = entry
			found = true
			break
		}
	}
	if !found {
		if n := len(lines); n > 0 && !endsWithNL(lines[n-1]) {
			lines[n-1] += "\n"
		}
		lines = append(lines, entry)
	}
	_, err := os.Stat(path)
	return WriteLines(path, lines, err == nil)
}

func endsWithNL(s string) bool { return len(s) > 0 && s[len(s)-1] == '\n' }

// Remove deletes every assignment of key. Returns whether anything was removed.
func Remove(path, key string) (bool, error) {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	lines, err := readSanitized(path)
	if err != nil {
		return false, err
	}
	var kept []string
	found := false
	for _, line := range lines {
		if LineDefinesKey(line, key) {
			found = true
			continue
		}
		kept = append(kept, line)
	}
	if !found {
		return false, nil
	}
	return true, WriteLines(path, kept, true)
}

// Get resolves key from os.Environ first, then the .env file (get_env_value).
func Get(path, key string) (string, bool) {
	if v, ok := os.LookupEnv(key); ok {
		return v, true
	}
	m := ParseFile(path)
	v, ok := m[key]
	return v, ok
}
