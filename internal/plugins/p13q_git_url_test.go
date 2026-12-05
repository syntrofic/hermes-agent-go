package plugins

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveGitURLParity(t *testing.T) {
	cases := []struct {
		in, url, sub string
		err          bool
	}{
		{"owner/repo", "https://github.com/owner/repo.git", "", false},
		{"owner/repo/path/to/plugin", "https://github.com/owner/repo.git", "path/to/plugin", false},
		{"owner/repo#path/to", "https://github.com/owner/repo.git", "path/to", false},
		{"https://github.com/owner/repo.git", "https://github.com/owner/repo.git", "", false},
		{"https://github.com/owner/repo/tree/main/plugins/foo", "https://github.com/owner/repo.git", "plugins/foo", false},
		{"https://github.com/owner/repo/blob/main/x", "https://github.com/owner/repo.git", "", false},
		{"https://gitlab.com/a/b.git/subdir", "https://gitlab.com/a/b.git", "subdir", false},
		{"git@github.com:o/r.git", "git@github.com:o/r.git", "", false},
		{"https://github.com/o/r.git#sub", "https://github.com/o/r.git", "sub", false},
		{"solo", "", "", true},
	}
	for _, c := range cases {
		url, sub, err := ResolveGitURL(c.in)
		if c.err {
			if err == nil || !strings.Contains(err.Error(), "Invalid plugin identifier") {
				t.Fatalf("%q: err=%v", c.in, err)
			}
			continue
		}
		if err != nil || url != c.url || sub != c.sub {
			t.Fatalf("%q: got (%q,%q,%v) want (%q,%q)", c.in, url, sub, err, c.url, c.sub)
		}
	}
}

func TestSanitizePluginNameParity(t *testing.T) {
	root := t.TempDir()
	got, err := SanitizePluginName("web/firecrawl", root, true)
	if err != nil || got != filepath.Join(filepath.Clean(root), "web", "firecrawl") {
		t.Fatalf("%q %v", got, err)
	}
	_, err = SanitizePluginName("web/firecrawl", root, false)
	if err == nil || !strings.Contains(err.Error(), "must not contain '/'") {
		t.Fatalf("%v", err)
	}
	_, err = SanitizePluginName("..", root, true)
	if err == nil || !strings.Contains(err.Error(), "must not reference") {
		t.Fatalf("%v", err)
	}
	_, err = SanitizePluginName("a/../../etc", root, true)
	if err == nil || !strings.Contains(err.Error(), "must not contain '..'") {
		t.Fatalf("%v", err)
	}
	_, err = SanitizePluginName("", root, false)
	if err == nil || err.Error() != "Plugin name must not be empty." {
		t.Fatalf("%v", err)
	}
}

func TestCloneAndUnknownMessages(t *testing.T) {
	msg := CloneFailureMessage("https://example.invalid/TESTONLY/r.git", "TESTONLY-git-err")
	if !strings.Contains(msg, "Could not download") || !strings.Contains(msg, "TESTONLY-git-err") {
		t.Fatalf("%q", msg)
	}
	if !strings.Contains(msg, "hermes plugins search") {
		t.Fatalf("%q", msg)
	}
	u := UnknownPluginMessage("missing", false, "")
	if !strings.Contains(u, "No plugin named 'missing'") || !strings.Contains(u, "hermes plugins list") {
		t.Fatalf("%q", u)
	}
	u = UnknownPluginMessage("missing", true, "")
	if !strings.Contains(u, "only works on downloaded plugins") {
		t.Fatalf("%q", u)
	}
	hint := LeftCoreMovedInstallHint("observability/langfuse")
	if !strings.Contains(hint, "langfuse") || !strings.Contains(hint, "hermes plugins install langfuse") {
		t.Fatalf("%q", hint)
	}
	u = UnknownPluginMessage("observability/langfuse", false, hint+".")
	if !strings.Contains(u, "Install the 'langfuse'") {
		t.Fatalf("%q", u)
	}
	if ClampCloneTimeoutSeconds(0) != DefaultCloneTimeoutSeconds {
		t.Fatal("default")
	}
	if ClampCloneTimeoutSeconds(99999) != MaxCloneTimeoutSeconds {
		t.Fatal("max")
	}
	if CloneTimeoutHint == "" {
		t.Fatal("hint")
	}
}
