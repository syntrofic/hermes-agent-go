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

func TestInstallPackPluginsLocalGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git missing")
	}
	home := t.TempDir()
	psrc := t.TempDir()
	os.WriteFile(filepath.Join(psrc, "plugin.yaml"), []byte("name: packplug\nversion: 0.1.0\ndescription: TESTONLY\n"), 0o644)
	os.WriteFile(filepath.Join(psrc, "__init__.py"), []byte("def register(ctx):\n    pass\n"), 0o644)
	run := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=TESTONLY", "GIT_AUTHOR_EMAIL=testonly@example.invalid",
			"GIT_COMMITTER_NAME=TESTONLY", "GIT_COMMITTER_EMAIL=testonly@example.invalid",
			"GIT_AUTHOR_DATE=2020-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2020-01-01T00:00:00Z",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	run(psrc, "git", "init", "-q")
	run(psrc, "git", "add", "-A")
	run(psrc, "git", "commit", "-q", "-m", "init")
	shaBytes, _ := exec.Command("git", "-C", psrc, "rev-parse", "HEAD").Output()
	sha := strings.TrimSpace(string(shaBytes))
	bare := filepath.Join(t.TempDir(), "packplug.git")
	if out, err := exec.Command("git", "clone", "-q", "--bare", psrc, bare).CombinedOutput(); err != nil {
		t.Fatalf("bare: %v %s", err, out)
	}
	fileURL := "file://" + bare
	text := "name: testpack\nplugins:\n  - repo: " + fileURL + "\n    ref: " + sha + "\n"
	pack, err := ParsePack(text, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	resolved := ResolvePackPlugins(pack, nil)
	if len(resolved) != 1 || resolved[0].Identifier == "" {
		t.Fatalf("%#v", resolved)
	}
	var buf bytes.Buffer
	results := InstallPackPlugins(context.Background(), home, pack, resolved, false, &buf)
	if len(results) != 1 || !results[0].OK {
		t.Fatalf("results=%#v log=%s", results, buf.String())
	}
	if results[0].InstalledName != "packplug" {
		t.Fatalf("%q", results[0].InstalledName)
	}
}

func TestInstallPackPluginsUnresolved(t *testing.T) {
	sha := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	pack, err := ParsePack("name: p\nplugins:\n  - name: missing\n    ref: "+sha+"\n", "t")
	if err != nil {
		t.Fatal(err)
	}
	resolved := ResolvePackPlugins(pack, nil)
	results := InstallPackPlugins(context.Background(), t.TempDir(), pack, resolved, false, nil)
	if len(results) != 1 || results[0].OK {
		t.Fatalf("%#v", results)
	}
}
