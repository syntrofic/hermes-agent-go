package plugins

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestFormatUpdateAllPlanTableShape(t *testing.T) {
	t.Setenv("COLUMNS", "100")
	rows := []CheckResult{{
		Name: "upallplug", Klass: "catalog",
		Current: "690069a8e35c2d41cdb7d3d045c5ee1f8c9ce95c",
		Latest:  "3caa28d073524a751ab1adf85a5521cb8f24b879",
	}}
	out := FormatUpdateAllPlanTable(rows)
	if !strings.Contains(out, "Plugin updates available") {
		t.Fatalf("title missing: %q", out)
	}
	if !strings.Contains(out, "upallplug") || !strings.Contains(out, "catalog re-pin") {
		t.Fatalf("%q", out)
	}
	if !strings.Contains(out, "690069a8e35c") || !strings.Contains(out, "3caa28d07352") {
		t.Fatalf("truncated sha missing: %q", out)
	}
	if !strings.Contains(out, "┏") {
		t.Fatalf("no box: %q", out)
	}
}

func TestScanInstalledCatalogAtPinAndBehind(t *testing.T) {
	home := t.TempDir()
	sha := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	neu := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	dir := filepath.Join(home, "plugins", "upallplug")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte("name: upallplug\n"), 0o644)
	_ = WriteInstallMetadata(home, InstallMetadata{
		"upallplug": {
			"pinned": true, "revision": sha,
			"source": "https://github.com/TESTONLY/upallplug.git",
			"catalog": map[string]any{
				"name": "upallplug", "repo": "https://github.com/TESTONLY/upallplug.git",
				"tier": "community", "pin": sha, "sha": sha,
			},
		},
	})
	cat := t.TempDir()
	os.WriteFile(filepath.Join(cat, "upallplug.yaml"), []byte(
		"name: upallplug\nrepo: https://github.com/TESTONLY/upallplug.git\n"+
			"sha: "+sha+"\ntier: community\ncategory: tools\n"+
			"description: T\nmaintainer: TESTONLY\n"), 0o644)
	t.Setenv("HERMES_PLUGIN_CATALOG", cat)

	rows := ScanInstalledForUpdates(home)
	if len(rows) != 1 || rows[0].UpdateAvailable == nil || *rows[0].UpdateAvailable {
		t.Fatalf("at pin: %+v", rows)
	}

	os.WriteFile(filepath.Join(cat, "upallplug.yaml"), []byte(
		"name: upallplug\nrepo: https://github.com/TESTONLY/upallplug.git\n"+
			"sha: "+neu+"\ntier: community\ncategory: tools\n"+
			"description: T\nmaintainer: TESTONLY\n"), 0o644)
	rows = ScanInstalledForUpdates(home)
	if len(rows) != 1 || rows[0].UpdateAvailable == nil || !*rows[0].UpdateAvailable {
		t.Fatalf("behind: %+v", rows)
	}
	if rows[0].Latest != neu {
		t.Fatalf("latest %q", rows[0].Latest)
	}
}

func TestUpdateAllEmptyAndRefuse(t *testing.T) {
	home := t.TempDir()
	var buf bytes.Buffer
	oc, failed, err := UpdateAll(context.Background(), home, UpdateAllOptions{Yes: true}, &buf, nil)
	if err != nil || failed || len(oc) != 0 {
		t.Fatalf("empty: oc=%v failed=%v err=%v", oc, failed, err)
	}
	if !strings.Contains(buf.String(), UpdateAllNoneToApplyLine()) {
		t.Fatalf("%q", buf.String())
	}

	sha := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	neu := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	dir := filepath.Join(home, "plugins", "upallplug")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte("name: upallplug\n"), 0o644)
	_ = WriteInstallMetadata(home, InstallMetadata{
		"upallplug": {
			"pinned": true, "revision": sha,
			"catalog": map[string]any{
				"name": "upallplug", "repo": "https://github.com/TESTONLY/upallplug.git",
				"tier": "community", "pin": sha, "sha": sha,
			},
		},
	})
	cat := t.TempDir()
	os.WriteFile(filepath.Join(cat, "upallplug.yaml"), []byte(
		"name: upallplug\nrepo: https://github.com/TESTONLY/upallplug.git\n"+
			"sha: "+neu+"\ntier: community\ncategory: tools\n"+
			"description: T\nmaintainer: TESTONLY\n"), 0o644)
	t.Setenv("HERMES_PLUGIN_CATALOG", cat)
	t.Setenv("COLUMNS", "100")

	buf.Reset()
	_, _, err = UpdateAll(context.Background(), home, UpdateAllOptions{}, &buf, nil)
	if err == nil || !strings.Contains(err.Error(), "no terminal to confirm") {
		t.Fatalf("refuse err=%v buf=%q", err, buf.String())
	}
	if !strings.Contains(buf.String(), "Plugin updates available") {
		t.Fatalf("table missing: %q", buf.String())
	}
}

func TestUpdateAllYesRepinLocalGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git missing")
	}
	home := t.TempDir()
	psrc := t.TempDir()
	os.WriteFile(filepath.Join(psrc, "plugin.yaml"), []byte("name: upallplug\nversion: 0.1.0\ndescription: T\n"), 0o644)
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
	os.WriteFile(filepath.Join(psrc, "plugin.yaml"), []byte("name: upallplug\nversion: 0.2.0\ndescription: T2\n"), 0o644)
	run(psrc, "git", "add", "-A")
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
	bare := filepath.Join(t.TempDir(), "upallplug.git")
	run(t.TempDir(), "git", "clone", "-q", "--bare", psrc, bare)

	plug := filepath.Join(home, "plugins", "upallplug")
	run(t.TempDir(), "git", "clone", "-q", bare, plug)
	run(plug, "git", "checkout", "-q", old)
	_ = WriteInstallMetadata(home, InstallMetadata{
		"upallplug": {
			"pinned": true, "revision": old,
			"source": "https://github.com/TESTONLY/upallplug.git",
			"catalog": map[string]any{
				"name": "upallplug", "repo": "https://github.com/TESTONLY/upallplug.git",
				"tier": "community", "pin": old, "sha": old,
			},
		},
	})
	cat := t.TempDir()
	os.WriteFile(filepath.Join(cat, "upallplug.yaml"), []byte(
		"name: upallplug\nrepo: https://github.com/TESTONLY/upallplug.git\n"+
			"sha: "+neu+"\ntier: community\ncategory: tools\n"+
			"description: T\nmaintainer: TESTONLY\n"), 0o644)
	t.Setenv("HERMES_PLUGIN_CATALOG", cat)
	t.Setenv("COLUMNS", "100")
	rewriteGitURLForTest = func(u string) string {
		if strings.Contains(u, "TESTONLY/upallplug") {
			return "file://" + bare
		}
		return u
	}
	t.Cleanup(func() { rewriteGitURLForTest = nil })

	var buf bytes.Buffer
	oc, failed, err := UpdateAll(context.Background(), home, UpdateAllOptions{Yes: true}, &buf, nil)
	if err != nil || failed {
		t.Fatalf("err=%v failed=%v buf=%s", err, failed, buf.String())
	}
	if len(oc) != 1 || oc[0].Status != "updated" {
		t.Fatalf("%+v buf=%s", oc, buf.String())
	}
	meta := ReadInstallMetadata(home)
	rev := asString(meta["upallplug"]["revision"])
	if rev != neu {
		t.Fatalf("revision %q want %q", rev, neu)
	}
}

func TestUpdateAllCancel(t *testing.T) {
	home := t.TempDir()
	sha := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	neu := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	dir := filepath.Join(home, "plugins", "upallplug")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte("name: upallplug\n"), 0o644)
	_ = WriteInstallMetadata(home, InstallMetadata{
		"upallplug": {
			"pinned": true, "revision": sha,
			"catalog": map[string]any{"name": "upallplug", "sha": sha, "pin": sha, "tier": "community"},
		},
	})
	cat := t.TempDir()
	os.WriteFile(filepath.Join(cat, "upallplug.yaml"), []byte(
		"name: upallplug\nrepo: https://github.com/TESTONLY/upallplug.git\n"+
			"sha: "+neu+"\ntier: community\ncategory: tools\ndescription: T\nmaintainer: T\n"), 0o644)
	t.Setenv("HERMES_PLUGIN_CATALOG", cat)
	t.Setenv("COLUMNS", "100")
	var buf bytes.Buffer
	oc, failed, err := UpdateAll(context.Background(), home, UpdateAllOptions{Interactive: true}, &buf, func(string) bool { return false })
	if err != nil || failed || len(oc) != 0 {
		t.Fatalf("oc=%v failed=%v err=%v", oc, failed, err)
	}
	if !strings.Contains(buf.String(), UpdateAllCancelledLine()) {
		t.Fatalf("%q", buf.String())
	}
}
