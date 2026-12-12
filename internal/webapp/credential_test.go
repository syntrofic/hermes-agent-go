package webapp

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWebappCredentialsAndLaunchPage(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "webapp")
	path := filepath.Join(dir, tokenFile)
	token, err := credential(home, false)
	if err != nil || !tokenShape.MatchString(token) {
		t.Fatal("no private session credential", err)
	}
	for path, mode := range map[string]os.FileMode{dir: 0700, path: 0600} {
		if info, e := os.Stat(path); e != nil || info.Mode().Perm() != mode {
			t.Fatal("permissions", path, e)
		}
	}
	if again, err := credential(home, false); err != nil || again != token {
		t.Fatal("unexpected restart rotation")
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	next, err := credential(home, false)
	if err != nil || next == token {
		t.Fatal("exposed credential reused")
	}
	if err := os.WriteFile(path, []byte("bad"), 0600); err != nil {
		t.Fatal(err)
	}
	if fresh, err := credential(home, false); err != nil || !tokenShape.MatchString(fresh) {
		t.Fatal("bad credential reused")
	}
	first, err := LaunchPage(home, "http://127.0.0.1:9120/webapp/launch#ticket="+secret())
	if err != nil {
		t.Fatal(err)
	}
	link := "http://127.0.0.1:9120/webapp/launch#ticket=" + secret() + "&query=x"
	second, err := LaunchPage(home, link)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(first); !os.IsNotExist(err) {
		t.Fatal("old launch page retained")
	}
	if info, err := os.Stat(second); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("unsafe page")
	}
	data, err := os.ReadFile(second)
	if err != nil || !strings.Contains(string(data), "&amp;query=x") || strings.Contains(string(data), token) {
		t.Fatal("page leaked credential")
	}
}

func TestWebappRejectUnsafeCredentialPaths(t *testing.T) {
	for _, kind := range []string{"folder", "symlink", "hardlink"} {
		t.Run(kind, func(t *testing.T) {
			home, outside := t.TempDir(), t.TempDir()
			folder := filepath.Join(home, "webapp")
			external := filepath.Join(outside, tokenFile)
			if err := os.WriteFile(external, []byte("preserve"), 0600); err != nil {
				t.Fatal(err)
			}
			if kind == "folder" {
				if err := os.Symlink(outside, folder); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.Mkdir(folder, 0700); err != nil {
					t.Fatal(err)
				}
				link := os.Symlink
				if kind == "hardlink" {
					link = os.Link
				}
				if err := link(external, filepath.Join(folder, tokenFile)); err != nil {
					t.Fatal(err)
				}
			}
			if err := RotateOffline(home); err == nil {
				t.Fatal("accepted unsafe path")
			}
			if got, err := os.ReadFile(external); err != nil || string(got) != "preserve" {
				t.Fatal("modified external file")
			}
		})
	}
}

func TestWebappTicketLifetimeAndScope(t *testing.T) {
	l := &Listener{pending: make(map[[32]byte]grant)}
	ticket, err := l.mint("window", launchTTL)
	if err != nil || l.redeem(ticket, "gateway") || !l.redeem(ticket, "window") || l.redeem(ticket, "window") {
		t.Fatal("scope or one-use failure")
	}
	ticket, _ = l.mint("window", launchTTL)
	l.pending[sha256.Sum256([]byte(ticket))] = grant{"window", time.Now().Add(-time.Second)}
	if l.redeem(ticket, "window") {
		t.Fatal("expired ticket reused")
	}
	for i := 0; i < maxPending; i++ {
		if _, err := l.mint("gateway", socketTTL); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := l.mint("gateway", socketTTL); err == nil {
		t.Fatal("ticket capacity ignored")
	}
}

func TestWebappPublicListenerRefused(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("HERMES_HOME", home)
	for _, option := range []string{"host: 0.0.0.0", "host: 127.0.0.2", "host: '[::]'", "host: 192.0.2.1", "public_url: https://public.example", "public_url: http://127.0.0.1:9120"} {
		if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(fmt.Sprintf("webapp:\n  enabled: true\n  %s\n", option)), 0600); err != nil {
			t.Fatal(err)
		}
		if s := ReadSettings(home); s.Enabled || s.Reason == "" {
			t.Fatalf("unprotected public listener for %s", option)
		}
	}
}

func TestWebappBuiltReceipt(t *testing.T) {
	dist := os.Getenv("HERMES_TEST_WEBAPP_BUILD")
	if dist == "" {
		t.Skip("set HERMES_TEST_WEBAPP_BUILD to a build_webapp.sh product")
	}
	if !Current(dist) {
		t.Fatal("build receipt doesn't match pinned renderer")
	}
}
