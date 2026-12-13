package botdesktop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPublishedEnvRequiresVerifiedDesktop(t *testing.T) {
	d := isolated(t)
	if got := d.PublishedEnv(); len(got) != 0 {
		t.Fatalf("unpublished environment leaked: %#v", got)
	}
	if err := d.ensure(); err != nil {
		t.Fatal(err)
	}
	if err := d.write("env", []byte("DISPLAY=:37\nXAUTHORITY=/tmp/xauth\nSECRET=do-not-publish\n")); err != nil {
		t.Fatal(err)
	}
	if got := d.PublishedEnv(); len(got) != 0 {
		t.Fatalf("unverified launcher environment leaked: %#v", got)
	}
}

func TestDockBrowserUsesOneExecutableAndQuotedProfile(t *testing.T) {
	home := t.TempDir()
	executable := filepath.Join(home, "Chrome With Space")
	if err := os.WriteFile(executable, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(home, "profile with space")
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("browser:\n  executable_path: "+strconvQuote(executable)+"\n  user_data_dir: "+strconvQuote(profile)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	chosen, line := DockBrowser(home)
	if chosen != executable || BrowserProfileDir(home) != profile {
		t.Fatalf("dock identity = %q, %q", chosen, BrowserProfileDir(home))
	}
	if !strings.HasPrefix(line, `Exec="`+strings.ReplaceAll(executable, `\`, `\\`)+`"`) || !strings.Contains(line, `--user-data-dir=`+strings.ReplaceAll(profile, `\`, `\\`)+`"`) {
		t.Fatalf("dock Exec line was not quoted: %s", line)
	}
	for _, flag := range []string{"--remote-debugging-port=0", "--test-type", "--disk-cache-size=268435456"} {
		if !strings.Contains(line, flag) {
			t.Fatalf("dock Exec line missing %q: %s", flag, line)
		}
	}
}

func TestDockBrowserPinnedProfileExpansion(t *testing.T) {
	home := t.TempDir()
	userHome := t.TempDir()
	t.Setenv("HOME", userHome)
	for _, test := range []struct{ pinned, want string }{
		{"pin", filepath.Join(home, "pin")},
		{"~/pin", filepath.Join(userHome, "pin")},
	} {
		if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("browser:\n  user_data_dir: "+strconvQuote(test.pinned)+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := BrowserProfileDir(home); got != test.want {
			t.Fatalf("profile for %q = %q, want %q", test.pinned, got, test.want)
		}
	}
}

func strconvQuote(value string) string {
	return `"` + strings.ReplaceAll(strings.ReplaceAll(value, `\`, `\\`), `"`, `\"`) + `"`
}
