package plugins

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallCatalogEntryLocalGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git missing")
	}
	home := t.TempDir()
	psrc := t.TempDir()
	os.WriteFile(filepath.Join(psrc, "plugin.yaml"), []byte("name: catplug\nversion: 0.1.0\ndescription: TESTONLY\n"), 0o644)
	os.WriteFile(filepath.Join(psrc, "__init__.py"), []byte("def register(ctx):\n    pass\n"), 0o644)
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = psrc
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=TESTONLY", "GIT_AUTHOR_EMAIL=testonly@example.invalid",
			"GIT_COMMITTER_NAME=TESTONLY", "GIT_COMMITTER_EMAIL=testonly@example.invalid",
			"GIT_AUTHOR_DATE=2020-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2020-01-01T00:00:00Z",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	run("git", "init", "-q")
	run("git", "add", "-A")
	run("git", "commit", "-q", "-m", "init")
	shaBytes, _ := exec.Command("git", "-C", psrc, "rev-parse", "HEAD").Output()
	sha := strings.TrimSpace(string(shaBytes))
	bare := filepath.Join(t.TempDir(), "catplug.git")
	if out, err := exec.Command("git", "clone", "-q", "--bare", psrc, bare).CombinedOutput(); err != nil {
		t.Fatalf("bare: %v %s", err, out)
	}
	httpsURL := "https://github.com/TESTONLY/catplug.git"
	rewriteGitURLForTest = func(u string) string {
		if u == httpsURL || strings.HasPrefix(u, httpsURL) {
			return "file://" + bare
		}
		return u
	}
	t.Cleanup(func() { rewriteGitURLForTest = nil })

	entry := CatalogEntry{
		Name: "catplug", Repo: httpsURL, SHA: sha,
		Tier: "community", Category: "tools",
		Description: "TESTONLY catplug", Maintainer: "TESTONLY",
	}
	falseVal := false
	res, err := InstallCatalogEntry(context.Background(), home, entry, InstallOptions{Enable: &falseVal})
	if err != nil {
		t.Fatal(err)
	}
	if res.InstalledName != "catplug" {
		t.Fatalf("name=%q", res.InstalledName)
	}
	meta := ReadInstallMetadata(home)
	rec := meta["catplug"]
	if rec == nil {
		t.Fatal("missing metadata")
	}
	block, _ := rec["catalog"].(map[string]any)
	if block == nil || asString(block["name"]) != "catplug" {
		t.Fatalf("catalog block=%v", rec)
	}
	if _, err := os.Stat(filepath.Join(res.Target, ".hermes-catalog.json")); err != nil {
		t.Fatalf("sidecar: %v", err)
	}
}

func TestInstallFromGitBareCatalogMiss(t *testing.T) {
	ResetLiveFetchFailureForTest()
	t.Cleanup(func() {
		SetLiveCatalogURLForTest("")
		ResetLiveFetchFailureForTest()
		os.Unsetenv("HERMES_PLUGIN_CATALOG")
	})
	home := t.TempDir()
	sURL := "http://127.0.0.1:1/docs/api/plugin-catalog.json" // closed port
	SetLiveCatalogURLForTest(sURL)
	_, err := InstallFromGit(context.Background(), home, "nosuch-catalog-plugin-xyz", InstallOptions{})
	if err == nil || !strings.Contains(err.Error(), "not in the Hermes plugin catalog") {
		t.Fatalf("got %v", err)
	}
}
