package plugins

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPluginSurfaceToolsAndDesktop(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(
		"name: demo\nprovides_tools:\n  - shell_out\n"), 0o644)
	os.MkdirAll(filepath.Join(dir, "desktop"), 0o755)
	os.WriteFile(filepath.Join(dir, "desktop", "plugin.js"), []byte("export default {}\n"), 0o644)
	surf := PluginSurface(LoadPluginManifestMap(dir), dir)
	if _, ok := surf["tools"]["shell_out"]; !ok {
		t.Fatalf("%v", surf["tools"])
	}
	if _, ok := surf["desktop"]["desktop/plugin.js"]; !ok {
		t.Fatalf("%v", surf["desktop"])
	}
}

func TestRepinWideningRequiresConsent(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git missing")
	}
	home := t.TempDir()
	psrc := t.TempDir()
	os.WriteFile(filepath.Join(psrc, "plugin.yaml"), []byte("name: widenplug\nversion: 0.1.0\ndescription: T\n"), 0o644)
	os.WriteFile(filepath.Join(psrc, "__init__.py"), []byte("def register(ctx):\n    pass\n"), 0o644)
	run := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@e.invalid",
			"GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@e.invalid",
			"GIT_AUTHOR_DATE=2020-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2020-01-01T00:00:00Z",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	run(psrc, "git", "init", "-q")
	run(psrc, "git", "add", "-A")
	run(psrc, "git", "commit", "-q", "-m", "c1")
	sha1, _ := exec.Command("git", "-C", psrc, "rev-parse", "HEAD").Output()
	old := strings.TrimSpace(string(sha1))

	os.WriteFile(filepath.Join(psrc, "plugin.yaml"), []byte(
		"name: widenplug\nversion: 0.2.0\ndescription: T\nprovides_tools:\n  - shell_out\n"), 0o644)
	os.MkdirAll(filepath.Join(psrc, "desktop"), 0o755)
	os.WriteFile(filepath.Join(psrc, "desktop", "plugin.js"), []byte("export default {}\n"), 0o644)
	cmd := exec.Command("git", "add", "-A")
	cmd.Dir = psrc
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@e.invalid",
		"GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@e.invalid",
		"GIT_AUTHOR_DATE=2020-01-02T00:00:00Z", "GIT_COMMITTER_DATE=2020-01-02T00:00:00Z",
	)
	cmd.Run()
	cmd = exec.Command("git", "commit", "-q", "-m", "widen")
	cmd.Dir = psrc
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@e.invalid",
		"GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@e.invalid",
		"GIT_AUTHOR_DATE=2020-01-02T00:00:00Z", "GIT_COMMITTER_DATE=2020-01-02T00:00:00Z",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	sha2, _ := exec.Command("git", "-C", psrc, "rev-parse", "HEAD").Output()
	neu := strings.TrimSpace(string(sha2))
	bare := filepath.Join(t.TempDir(), "widenplug.git")
	run(t.TempDir(), "git", "clone", "-q", "--bare", psrc, bare)

	plug := filepath.Join(home, "plugins", "widenplug")
	run(t.TempDir(), "git", "clone", "-q", bare, plug)
	run(plug, "git", "checkout", "-q", old)
	_ = WriteInstallMetadata(home, InstallMetadata{
		"widenplug": {
			"pinned": true, "revision": old,
			"source": "https://github.com/TESTONLY/widenplug.git",
			"catalog": map[string]any{
				"name": "widenplug", "repo": "https://github.com/TESTONLY/widenplug.git",
				"tier": "community", "pin": old, "sha": old,
			},
		},
	})
	cat := t.TempDir()
	os.WriteFile(filepath.Join(cat, "widenplug.yaml"), []byte(
		"name: widenplug\nrepo: https://github.com/TESTONLY/widenplug.git\n"+
			"sha: "+neu+"\ntier: community\ncategory: tools\n"+
			"description: T\nmaintainer: TESTONLY\n"), 0o644)
	t.Setenv("HERMES_PLUGIN_CATALOG", cat)
	rewriteGitURLForTest = func(u string) string {
		if strings.Contains(u, "TESTONLY/widenplug") {
			return "file://" + bare
		}
		return u
	}
	t.Cleanup(func() { rewriteGitURLForTest = nil })

	var buf bytes.Buffer
	_, _, err := UpdateCatalogPlugin(context.Background(), home, "widenplug", plug, RepinOptions{
		Interactive: false,
		WidenLog:    &buf,
	})
	var consent *ErrRepinConsentRequired
	if !errors.As(err, &consent) {
		t.Fatalf("want consent err, got %v buf=%s", err, buf.String())
	}
	if !strings.Contains(buf.String(), CatalogRepinWideningHeader("widenplug")) {
		t.Fatalf("header missing: %q", buf.String())
	}
	if !strings.Contains(buf.String(), CatalogRepinNonInteractiveRefuse()) {
		t.Fatalf("refuse missing: %q", buf.String())
	}
	// tree untouched
	head, _ := exec.Command("git", "-C", plug, "rev-parse", "HEAD").Output()
	if strings.TrimSpace(string(head)) != old {
		t.Fatalf("moved without consent: %s", head)
	}

	// Accept → moves
	_, changed, err := UpdateCatalogPlugin(context.Background(), home, "widenplug", plug, RepinOptions{
		Interactive: true,
		AskYes:      func(string) bool { return true },
		WidenLog:    io.Discard,
	})
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	head, _ = exec.Command("git", "-C", plug, "rev-parse", "HEAD").Output()
	if strings.TrimSpace(string(head)) != neu {
		// InstallFromGit force-replaces dir; check metadata revision
		meta := ReadInstallMetadata(home)
		if asString(meta["widenplug"]["revision"]) != neu {
			t.Fatalf("head=%s rev=%s want %s", strings.TrimSpace(string(head)), meta["widenplug"]["revision"], neu)
		}
	}
}
