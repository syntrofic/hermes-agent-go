package profile

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

// RestoreAliases only publishes new wrappers for verified profile names.
// Existing third-party scripts and symbolic links must survive archive imports.
func RestoreAliases(dir string, out io.Writer) []string {
	profiles := filepath.Join(dir, "profiles")
	st, err := os.Lstat(profiles)
	if err != nil || !st.IsDir() {
		return nil
	}
	dirs, _ := os.ReadDir(profiles)
	var names, created, skipped []string
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		name := d.Name()
		found := false
		for _, marker := range []string{"config.yaml", ".env"} {
			st, e := os.Lstat(filepath.Join(profiles, name, marker))
			if e == nil && st.Mode().IsRegular() {
				found = true
				break
			}
		}
		if !found {
			continue
		}
		names = append(names, name)
		if collision := restoreAlias(name); collision != "" {
			fmt.Fprintf(out, "  Skipped alias '%s': %s\n", name, collision)
			skipped = append(skipped, name)
		} else {
			created = append(created, name)
		}
	}
	if len(created) > 0 {
		fmt.Fprintf(out, "\n  Profile aliases restored: %s\n", strings.Join(created, ", "))
	}
	if len(skipped) > 0 {
		fmt.Fprintf(out, "  Profile aliases skipped:  %s\n", strings.Join(skipped, ", "))
	}
	if len(names) > 0 && !wrapperDirInPATH() {
		fmt.Fprintf(out, "\n  Note: %s is not in your PATH.\n  Add to your shell config (~/.bashrc or ~/.zshrc):\n    export PATH=\"$HOME/.local/bin:$PATH\"\n", wrapperDir())
	}
	return names
}

func restoreAlias(name string) string {
	if reason := checkAliasCollision(name); reason != "" {
		return reason
	}
	canon, err := home.NormalizeProfileName(name)
	if err != nil || canon != name {
		return "invalid profile alias"
	}
	dir := wrapperDir()
	if !filepath.IsAbs(dir) {
		return "home directory is unavailable"
	}
	for _, path := range []string{filepath.Dir(dir), dir} {
		st, err := os.Lstat(path)
		if err == nil && !st.IsDir() {
			return "unsafe alias directory"
		}
	}
	if err = os.MkdirAll(dir, 0755); err != nil {
		return err.Error()
	}
	target := filepath.Join(dir, canon)
	if st, e := os.Lstat(target); e == nil {
		if st.Mode().IsRegular() && isOurWrapper(target) {
			return ""
		}
		return "alias already exists"
	}
	f, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0755)
	if err != nil {
		return err.Error()
	}
	_, err = fmt.Fprintf(f, "#!/bin/sh\nexec hermes -p %s \"$@\"\n", shQuote(canon))
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		_ = os.Remove(target)
		return err.Error()
	}
	return ""
}
