package cli

import (
	"archive/tar"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The recorded Linux profile cases refer to the host's ls and symlink mode.
// Darwin places ls in /bin and applies the caller's umask to symlinks.
// Discover those two values for the host, leaving regular file and directory
// permissions, link destinations, file contents and CLI output intact.
func profilePlatformFixture(t *testing.T, tc *oracleHomeCase) {
	if runtime.GOOS != "darwin" {
		return
	}
	switch tc.Name {
	case "profile_info_alias", "profile_rename_identity":
		ls, err := exec.LookPath("ls")
		if err != nil {
			t.Fatal(err)
		}
		for i := range tc.Steps {
			step := &tc.Steps[i]
			step.Stdout = strings.ReplaceAll(step.Stdout, "existing command (/usr/bin/ls)", "existing command ("+ls+")")
		}
	case "export_named_roundtrip", "export_outside_link_refused_on_import":
		link := filepath.Join(t.TempDir(), "probe")
		if err := os.Symlink("target", link); err != nil {
			t.Fatal(err)
		}
		info, err := os.Lstat(link)
		if err != nil {
			t.Fatal(err)
		}
		mode := fmt.Sprintf("0o%o", info.Mode().Perm())
		for _, step := range tc.Steps {
			for key, expected := range step.Files {
				if !strings.HasPrefix(key, "tar:") {
					continue
				}
				entries, _ := expected.([]any)
				for _, entry := range entries {
					fields, _ := entry.([]any)
					if len(fields) == 5 && fields[1] == string(rune(tar.TypeSymlink)) && fields[2] == "0o777" {
						fields[2] = mode
					}
				}
			}
		}
	}
}
