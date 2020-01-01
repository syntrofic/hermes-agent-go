package plugins

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRepinCatalogAlreadyAtPin(t *testing.T) {
	home := t.TempDir()
	sha := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	dir := filepath.Join(home, "plugins", "repinplug")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte("name: repinplug\n"), 0o644)
	meta := InstallMetadata{
		"repinplug": {
			"pinned": true, "revision": sha,
			"source": "https://github.com/TESTONLY/repinplug.git",
			"catalog": map[string]any{
				"name": "repinplug", "repo": "https://github.com/TESTONLY/repinplug.git",
				"tier": "community", "pin": sha, "sha": sha,
			},
		},
	}
	if err := WriteInstallMetadata(home, meta); err != nil {
		t.Fatal(err)
	}
	cat := t.TempDir()
	os.WriteFile(filepath.Join(cat, "repinplug.yaml"), []byte(
		"name: repinplug\nrepo: https://github.com/TESTONLY/repinplug.git\n"+
			"sha: "+sha+"\ntier: community\ncategory: tools\n"+
			"description: T\nmaintainer: TESTONLY\n"), 0o644)
	t.Setenv("HERMES_PLUGIN_CATALOG", cat)

	line, changed, err := UpdateCatalogPlugin(context.Background(), home, "repinplug", dir, RepinOptions{})
	if err != nil || changed {
		t.Fatalf("changed=%v err=%v line=%q", changed, err, line)
	}
	if !strings.Contains(line, "already at catalog pin") {
		t.Fatalf("%q", line)
	}
}

func TestRepinCatalogMissingEntry(t *testing.T) {
	home := t.TempDir()
	sha := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	dir := filepath.Join(home, "plugins", "repinplug")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte("name: repinplug\n"), 0o644)
	_ = WriteInstallMetadata(home, InstallMetadata{
		"repinplug": {
			"pinned": true, "revision": sha,
			"catalog": map[string]any{"name": "repinplug", "sha": sha, "tier": "community"},
		},
	})
	t.Setenv("HERMES_PLUGIN_CATALOG", t.TempDir()) // empty catalog
	_, _, err := UpdateCatalogPlugin(context.Background(), home, "repinplug", dir, RepinOptions{})
	if err == nil || !strings.Contains(err.Error(), "no longer in the catalog") {
		t.Fatalf("%v", err)
	}
}

func TestRepinCatalogHeldHermes(t *testing.T) {
	home := t.TempDir()
	old := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	neu := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	dir := filepath.Join(home, "plugins", "repinplug")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte("name: repinplug\n"), 0o644)
	_ = WriteInstallMetadata(home, InstallMetadata{
		"repinplug": {
			"pinned": true, "revision": old,
			"catalog": map[string]any{
				"name": "repinplug", "repo": "https://github.com/TESTONLY/repinplug.git",
				"sha": old, "pin": old, "tier": "community",
			},
		},
	})
	cat := t.TempDir()
	os.WriteFile(filepath.Join(cat, "repinplug.yaml"), []byte(
		"name: repinplug\nrepo: https://github.com/TESTONLY/repinplug.git\n"+
			"sha: "+neu+"\ntier: community\ncategory: tools\n"+
			"requires_hermes: \">=99.0.0\"\ndescription: T\nmaintainer: TESTONLY\n"), 0o644)
	t.Setenv("HERMES_PLUGIN_CATALOG", cat)
	_, _, err := UpdateCatalogPlugin(context.Background(), home, "repinplug", dir, RepinOptions{})
	if err == nil || !strings.Contains(err.Error(), "not applied") {
		t.Fatalf("%v", err)
	}
}

func TestRepinCatalogMovedLocalGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git missing")
	}
	home := t.TempDir()
	psrc := t.TempDir()
	os.WriteFile(filepath.Join(psrc, "plugin.yaml"), []byte("name: repinplug\nversion: 0.1.0\ndescription: T\n"), 0o644)
	os.WriteFile(filepath.Join(psrc, "__init__.py"), []byte("def register(ctx):\n    pass\n"), 0o644)
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = psrc
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@e.invalid",
			"GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@e.invalid",
			"GIT_AUTHOR_DATE=2020-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2020-01-01T00:00:00Z",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	run("git", "init", "-q")
	run("git", "add", "-A")
	run("git", "commit", "-q", "-m", "c1")
	sha1, _ := exec.Command("git", "-C", psrc, "rev-parse", "HEAD").Output()
	old := strings.TrimSpace(string(sha1))
	os.WriteFile(filepath.Join(psrc, "plugin.yaml"), []byte("name: repinplug\nversion: 0.2.0\ndescription: T2\n"), 0o644)
	run("git", "add", "-A")
	cmd := exec.Command("git", "commit", "-q", "-m", "c2")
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
	bare := filepath.Join(t.TempDir(), "repinplug.git")
	if out, err := exec.Command("git", "clone", "-q", "--bare", psrc, bare).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	httpsURL := "https://github.com/TESTONLY/repinplug.git"
	rewriteGitURLForTest = func(u string) string {
		if strings.Contains(u, "TESTONLY/repinplug") {
			return "file://" + bare
		}
		return u
	}
	t.Cleanup(func() { rewriteGitURLForTest = nil })

	// Install at old pin
	plugins := filepath.Join(home, "plugins")
	os.MkdirAll(plugins, 0o755)
	dir := filepath.Join(plugins, "repinplug")
	if out, err := exec.Command("git", "clone", "-q", bare, dir).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	exec.Command("git", "-C", dir, "checkout", "-q", old).Run()
	_ = WriteInstallMetadata(home, InstallMetadata{
		"repinplug": {
			"pinned": true, "revision": old, "source": httpsURL,
			"catalog": map[string]any{
				"name": "repinplug", "repo": httpsURL, "tier": "community", "pin": old, "sha": old,
			},
		},
	})
	cat := t.TempDir()
	os.WriteFile(filepath.Join(cat, "repinplug.yaml"), []byte(
		"name: repinplug\nrepo: "+httpsURL+"\nsha: "+neu+"\ntier: community\ncategory: tools\n"+
			"description: T\nmaintainer: TESTONLY\n"), 0o644)
	t.Setenv("HERMES_PLUGIN_CATALOG", cat)

	line, changed, err := UpdateCatalogPlugin(context.Background(), home, "repinplug", dir, RepinOptions{})
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v line=%q", changed, err, line)
	}
	if !strings.Contains(line, "updated to") {
		t.Fatalf("%q", line)
	}
	meta := ReadInstallMetadata(home)
	rec := meta["repinplug"]
	block, _ := rec["catalog"].(map[string]any)
	if asString(block["sha"]) != neu && asString(block["pin"]) != neu {
		raw, _ := json.Marshal(rec)
		t.Fatalf("metadata not re-pinned: %s", raw)
	}
}

func TestUpdatePluginRoutesCatalog(t *testing.T) {
	home := t.TempDir()
	sha := "cccccccccccccccccccccccccccccccccccccccc"
	dir := filepath.Join(home, "plugins", "repinplug")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte("name: repinplug\n"), 0o644)
	_ = WriteInstallMetadata(home, InstallMetadata{
		"repinplug": {
			"pinned": true, "revision": sha,
			"catalog": map[string]any{"name": "repinplug", "sha": sha, "tier": "community", "pin": sha,
				"repo": "https://github.com/TESTONLY/repinplug.git"},
		},
	})
	cat := t.TempDir()
	os.WriteFile(filepath.Join(cat, "repinplug.yaml"), []byte(
		"name: repinplug\nrepo: https://github.com/TESTONLY/repinplug.git\n"+
			"sha: "+sha+"\ntier: community\ncategory: tools\ndescription: T\nmaintainer: T\n"), 0o644)
	t.Setenv("HERMES_PLUGIN_CATALOG", cat)
	out, moved, err := UpdatePlugin(context.Background(), home, "repinplug", dir, UpdatePluginOptions{})
	if err != nil || moved {
		t.Fatalf("moved=%v err=%v out=%q", moved, err, out)
	}
}
