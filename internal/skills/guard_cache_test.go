package skills

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func TestGuardCacheTrustAndContents(t *testing.T) {
	path, cache := t.TempDir(), t.TempDir()
	filename := filepath.Join(path, "SKILL.md")
	save := func(s string) {
		t.Helper()
		if err := os.WriteFile(filename, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	save("sudo help\n")
	scan := func(source, url, trust string, fresh bool) SkillScanResult {
		t.Helper()
		got, prov := ScanSkillCached(path, source, url, cache, trust)
		if prov["fresh"] != fresh || prov["bundle_hash"] != "sha256:"+ContentDigest(path) {
			t.Fatal(prov)
		}
		findings := prov["findings"].([]any)
		if len(findings) != len(got.Findings) || findings[0].(*pyval.Map).M["pattern_id"] != got.Findings[0].PatternID {
			t.Fatal(prov)
		}
		return got
	}
	first := scan("somewhere", "url-a", "", true)
	second := scan("somewhere", "url-a", "", false)
	if !reflect.DeepEqual(first, second) || first.Verdict != "safe" {
		t.Fatal(first, second)
	}
	files, err := os.ReadDir(cache)
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	file := filepath.Join(cache, files[0].Name())
	for _, key := range []string{"scanner_version", "bundle_hash", "trust_level", "source", "source_url", "verdict", "summary", "scanned_at", "rules", "findings"} {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var broken map[string]any
		if err = json.Unmarshal(data, &broken); err != nil {
			t.Fatal(err)
		}
		broken[key] = "invalid"
		data, err = json.Marshal(broken)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
		scan("somewhere", "url-a", "", true)
	}
	if got := scan("somewhere", "url-a", "trusted", true); got.Verdict != "caution" || got.TrustLevel != "trusted" {
		t.Fatal(got)
	}
	scan("somewhere", "url-a", "trusted", false)
	scan("somewhere", "url-b", "trusted", true)
	scan("another", "url-a", "trusted", true)
	scan("somewhere", "url-a", "community", true)
	save("sudo help\nupdated\n")
	scan("somewhere", "url-a", "community", true)
	scan("somewhere", "url-a", "community", false)
}

func TestGuardCacheLinkIsolation(t *testing.T) {
	dir := t.TempDir()
	skill := filepath.Join(dir, "safe")
	cache := filepath.Join(dir, "cache")
	outside := t.TempDir()
	if err := os.Mkdir(skill, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, cache); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		got, prov := ScanSkillCached(skill, "community", "", cache, "")
		if got.Verdict != "safe" || prov["fresh"] != true {
			t.Fatal(got, prov)
		}
	}
	files, err := os.ReadDir(outside)
	if err != nil || len(files) != 0 {
		t.Fatal(files, err)
	}
	if err := os.Symlink(outside, filepath.Join(skill, "escape")); err != nil {
		t.Fatal(err)
	}
	got, prov := ScanSkillCached(skill, "community", "", cache, "")
	if got.Verdict != "dangerous" || prov["fresh"] != true {
		t.Fatal(got, prov)
	}
}

func TestGuardAdapterTrust(t *testing.T) {
	for _, reserved := range []string{"official", "agent-created", "skills.sh/official", "skils-sh/agent-created"} {
		bundle := &SkillBundle{Identifier: reserved, Source: "official", TrustLevel: "builtin"}
		if s, trust := ScanSourceForInstall(bundle, nil, "marker", UrlSource{}); s != "url" || trust != "" {
			t.Fatal(s, trust)
		}
		if s, trust := ScanSourceForInstall(bundle, nil, "marker", OfficialSource{}); s != "official" || trust != "" {
			t.Fatal(s, trust)
		}
		bundle.Metadata = map[string]any{"upstream_repo": "vendor/repo"}
		if s, trust := ScanSourceForInstall(bundle, nil, "marker", OfficialSource{}); s != "vendor/repo" || trust != "trusted" {
			t.Fatal(s, trust)
		}
	}
	for _, tc := range []struct{ id, want string }{
		{"owner/repo", "https://github.com/owner/repo"},
		{"owner/repo/path/more", "https://github.com/owner/repo/tree/main/path/more"},
	} {
		b := &SkillBundle{Source: "github", Identifier: tc.id}
		if got := SourceURLForBundle(b); got != tc.want {
			t.Fatal(got)
		}
		b.Metadata = map[string]any{"url": "preferred"}
		if got := SourceURLForBundle(b); got != "preferred" {
			t.Fatal(got)
		}
		b.Metadata["source_url"] = "best"
		if got := SourceURLForBundle(b); got != "best" {
			t.Fatal(got)
		}
	}
}

func TestGuardCacheLockFindings(t *testing.T) {
	t.Setenv("HERMES_HOME", t.TempDir())
	if err := EnsureHubDirs(); err != nil {
		t.Fatal(err)
	}
	path := t.TempDir()
	if err := os.WriteFile(filepath.Join(path, "SKILL.md"), []byte("sudo help\n"), 0600); err != nil {
		t.Fatal(err)
	}
	r, prov := ScanSkillCached(path, "community", "url", t.TempDir(), "")
	err := NewLockFile().RecordInstall("example", "url", "url", "community", r.Verdict, "hash", "example", []string{"SKILL.md"}, nil, prov)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(LockFilePath())
	if err != nil || !strings.Contains(string(raw), `"pattern_id": "sudo_usage"`) || !strings.Contains(string(raw), `"line": 1`) {
		t.Fatal(string(raw), err)
	}
}
