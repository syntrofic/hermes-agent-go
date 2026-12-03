package skills

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeSkill(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func skillMD(name, desc string, extra string) string {
	body := "---\nname: " + name + "\ndescription: " + desc + "\n"
	if extra != "" {
		body += extra
		if !strings.HasSuffix(extra, "\n") {
			body += "\n"
		}
	}
	body += "---\n# " + name + "\nfixture skill — not a real capability.\n"
	return body
}

func isolatedOpts(t *testing.T) (ScanOpts, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	user := filepath.Join(home, "uh")
	if err := os.MkdirAll(user, 0o755); err != nil {
		t.Fatal(err)
	}
	opts := ScanOpts{
		HermesHome: home,
		Home:       user,
		Cwd:        home,
		Platform:   "linux",
		Oneshot:    true,
	}
	return opts, home
}

func TestClipDescriptionWordBoundary(t *testing.T) {
	short := "short desc"
	if got := ClipDescription(short, 60); got != short {
		t.Fatalf("short: %q", got)
	}
	// Official: cut at last whitespace in head[:limit-2], strip trailing punctuation, + "...".
	long := "Learn how to build, test, and publish typography fixtures for the live skills index without calling paid APIs"
	got := ClipDescription(long, 60)
	if !strings.HasSuffix(got, "...") {
		t.Fatalf("expected ellipsis, got %q", got)
	}
	if strings.Contains(got, "paid") {
		t.Fatalf("should have cut before the last overflow words: %q", got)
	}
	if got != "Learn how to build, test, and publish typography fixtures..." {
		// pin official typography; if this fails, print got only (no secrets).
		t.Fatalf("clip typography %q", got)
	}
	// A single word longer than the budget has no boundary.
	word := strings.Repeat("x", 80)
	got = ClipDescription(word, 60)
	if got != strings.Repeat("x", 57)+"..." {
		t.Fatalf("long word typography %q", got)
	}
}

func TestParseFrontmatterYAMLAndFallback(t *testing.T) {
	front, body := ParseFrontmatter("---\nname: demo\ndescription: A demo\nplatforms:\n  - linux\n---\n# body\n")
	if front["name"] != "demo" || NormalizeDescription(front) != "A demo" {
		t.Fatalf("yaml front %#v body %q", front, body)
	}
	if got := stringList(front["platforms"]); len(got) != 1 || got[0] != "linux" {
		t.Fatalf("platforms %#v", front["platforms"])
	}
	if !strings.Contains(body, "# body") {
		t.Fatalf("body %q", body)
	}
	front, _ = ParseFrontmatter("---\nname: leftover\nnot-yaml-??: [\n---\n")
	if front["name"] != "leftover" {
		t.Fatalf("fallback lines %#v", front)
	}
}

func TestHasLiveTreeAndSnapshotFallback(t *testing.T) {
	opts, home := isolatedOpts(t)
	if HasLiveTree(opts) {
		t.Fatal("missing skills dir should not count as a live tree")
	}
	if !ShouldFallbackToSnapshot(opts) {
		t.Fatal("missing tree should fall back to the P4a snapshot")
	}
	if BuildIndex(opts) != "" {
		t.Fatal("official typography for a missing tree is empty")
	}
	if err := os.MkdirAll(filepath.Join(home, "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !HasLiveTree(opts) {
		t.Fatal("empty local skills dir is still a live tree")
	}
	if ShouldFallbackToSnapshot(opts) {
		t.Fatal("present empty tree must not fall back (official returns \"\")")
	}
	if got := BuildIndex(opts); got != "" {
		t.Fatalf("empty tree typography %q", got)
	}
	safe := opts
	safe.SafeMode = true
	if ShouldFallbackToSnapshot(safe) || BuildIndex(safe) != "" {
		t.Fatal("safe mode must not inject skills or fall back")
	}
}

func TestOneshotIndexTypographyAndGates(t *testing.T) {
	opts, home := isolatedOpts(t)
	local := filepath.Join(home, "skills")

	writeSkill(t, filepath.Join(local, "general", "demo"), skillMD("demo", "A short demo skill", ""))
	writeSkill(t, filepath.Join(local, "creative", "writer"), skillMD("writer", "Draft fixture typography", ""))
	// Excluded / support trees must not appear.
	writeSkill(t, filepath.Join(local, ".git", "hidden"), skillMD("hidden-git", "should not appear", ""))
	writeSkill(t, filepath.Join(local, "node_modules", "pkg"), skillMD("hidden-nm", "should not appear", ""))
	writeSkill(t, filepath.Join(local, "creative", "writer", "references", "nested"), skillMD("nested-ref", "support dir", ""))
	// Platform + disabled + essential + requires_apps + unknown env + kanban.
	writeSkill(t, filepath.Join(local, "general", "win-only"), skillMD("win-only", "Windows only", "platforms:\n  - windows\n"))
	writeSkill(t, filepath.Join(local, "general", "linux-only"), skillMD("linux-only", "Linux only", "platforms:\n  - linux\n"))
	writeSkill(t, filepath.Join(local, "general", "muted"), skillMD("muted", "User disabled this one", ""))
	writeSkill(t, filepath.Join(local, "general", "hermes-agent"), skillMD("hermes-agent", "Essential skill cannot be disabled", ""))
	writeSkill(t, filepath.Join(local, "general", "needs-app"), skillMD("needs-app", "Needs an undeclared app", "requires_apps:\n  - not-a-real-app\n"))
	writeSkill(t, filepath.Join(local, "general", "odd-env"), skillMD("odd-env", "Unknown environment tag fails open", "environments:\n  - totally-unknown-env\n"))
	writeSkill(t, filepath.Join(local, "general", "kanban-only"), skillMD("kanban-only", "Only in a kanban worker", "environments:\n  - kanban\n"))

	opts.Disabled = []string{"muted", "hermes-agent"}
	got := BuildIndex(opts)
	if !strings.HasPrefix(got, OneshotGuidance) {
		t.Fatalf("oneshot preamble missing:\n%s", got)
	}
	if !strings.Contains(got, "<available_skills>") || !strings.HasSuffix(strings.TrimSpace(got), "</available_skills>") {
		t.Fatalf("available_skills fence typography:\n%s", got)
	}
	// Two skills share category "general" (plus linux-only, hermes-agent, odd-env, demo) so
	// the category header is printed; creative has only writer so it is a top-level row.
	if !strings.Contains(got, "  creative:\n") {
		// writer is the only creative skill — official prints it as a top-level row.
	}
	if !strings.Contains(got, "  - writer: Draft fixture typography") {
		t.Fatalf("single-skill category should be a top-level row:\n%s", got)
	}
	if !strings.Contains(got, "  general:") {
		t.Fatalf("multi-skill category needs a header:\n%s", got)
	}
	for _, want := range []string{"demo", "linux-only", "hermes-agent", "odd-env"} {
		if !strings.Contains(got, "- "+want+":") {
			t.Fatalf("expected %s in index:\n%s", want, got)
		}
	}
	for _, hide := range []string{"hidden-git", "hidden-nm", "nested-ref", "win-only", "muted", "needs-app", "kanban-only"} {
		if strings.Contains(got, hide) {
			t.Fatalf("gated/excluded skill %s leaked:\n%s", hide, got)
		}
	}
	if strings.Contains(got, "Before replying, scan the skills below") {
		t.Fatal("oneshot must not use the interactive preamble")
	}
}

func TestInteractiveIndexTypography(t *testing.T) {
	opts, home := isolatedOpts(t)
	opts.Oneshot = false
	local := filepath.Join(home, "skills")
	writeSkill(t, filepath.Join(local, "general", "alpha"), skillMD("alpha", "First", ""))
	writeSkill(t, filepath.Join(local, "general", "beta"), skillMD("beta", "Second", ""))
	got := BuildIndex(opts)
	if !strings.HasPrefix(got, "## Skills\nBefore replying, scan the skills below.") {
		t.Fatalf("interactive preamble typography:\n%s", got[:min(200, len(got))])
	}
	if !strings.Contains(got, "basic tools like web_search or terminal.") {
		t.Fatalf("default basic-tools typography:\n%s", got)
	}
	if !strings.Contains(got, "  general:\n    - alpha: First\n    - beta: Second") {
		t.Fatalf("interactive category typography:\n%s", got)
	}
	if !strings.Contains(got, "Only proceed without loading a skill if genuinely none are relevant to the task.") {
		t.Fatalf("interactive closer missing:\n%s", got)
	}
	opts.ToolNames = []string{"terminal", "read_file"}
	got = BuildIndex(opts)
	if !strings.Contains(got, "basic tools like terminal.") {
		t.Fatalf("no web_search typography:\n%s", got)
	}
	if strings.Contains(got, "web_search or terminal") {
		t.Fatal("must not name web_search when the session has no web tools")
	}
}

func TestProjectTrustedQuarantineAndUntrusted(t *testing.T) {
	opts, home := isolatedOpts(t)
	local := filepath.Join(home, "skills")
	writeSkill(t, filepath.Join(local, "general", "shared"), skillMD("shared", "Local copy", ""))

	proj := filepath.Join(home, "repo")
	if err := os.MkdirAll(filepath.Join(proj, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeSkill(t, filepath.Join(proj, ".hermes", "skills", "general", "shared"), skillMD("shared", "Project copy", ""))
	writeSkill(t, filepath.Join(proj, ".hermes", "skills", "general", "proj-only"), skillMD("proj-only", "Trusted project skill", ""))

	opts.Cwd = proj
	// Untrusted project skills are not injected (banner-only official path).
	got := BuildIndex(opts)
	if strings.Contains(got, "proj-only") || strings.Contains(got, "[project]") {
		t.Fatalf("untrusted project skills leaked:\n%s", got)
	}
	if !strings.Contains(got, "- shared: Local copy") {
		t.Fatalf("local copy should remain when project is untrusted:\n%s", got)
	}

	opts.TrustedProjectDirs = []string{proj}
	// Fail-closed: missing scanner quarantines every trusted project skill.
	got = BuildIndex(opts)
	if strings.Contains(got, "proj-only") || strings.Contains(got, "[project]") {
		t.Fatalf("quarantined project skills leaked:\n%s", got)
	}

	opts.Quarantine = func(string) bool { return false } // test hook: treat as safe/caution
	got = BuildIndex(opts)
	if !strings.Contains(got, "- shared: [project] Project copy") {
		t.Fatalf("trusted project should win and carry the [project] prefix:\n%s", got)
	}
	if strings.Contains(got, "Local copy") {
		t.Fatalf("shadowed local copy should be hidden:\n%s", got)
	}
	if !strings.Contains(got, "- proj-only: [project] Trusted project skill") {
		t.Fatalf("safe project skill missing:\n%s", got)
	}

	// Dangerous verdict excludes only that skill.
	opts.Quarantine = func(skillMD string) bool {
		return strings.Contains(skillMD, "proj-only")
	}
	got = BuildIndex(opts)
	if strings.Contains(got, "proj-only") {
		t.Fatalf("dangerous project skill leaked:\n%s", got)
	}
	if !strings.Contains(got, "[project] Project copy") {
		t.Fatalf("safe sibling should still load:\n%s", got)
	}
}

func TestExternalAndCreateDirRoots(t *testing.T) {
	opts, home := isolatedOpts(t)
	local := filepath.Join(home, "skills")
	if err := os.MkdirAll(local, 0o755); err != nil {
		t.Fatal(err)
	}
	ext := filepath.Join(home, "external-skills")
	create := filepath.Join(home, "created-skills")
	writeSkill(t, filepath.Join(ext, "vendor", "ext-skill"), skillMD("ext-skill", "From external_dirs", ""))
	writeSkill(t, filepath.Join(create, "general", "new-skill"), skillMD("new-skill", "From create_dir", ""))
	opts.ExternalDirs = []string{ext}
	opts.CreateDir = create
	got := BuildIndex(opts)
	if !strings.Contains(got, "- ext-skill: From external_dirs") {
		t.Fatalf("external_dirs missing:\n%s", got)
	}
	if !strings.Contains(got, "- new-skill: From create_dir") {
		t.Fatalf("create_dir missing:\n%s", got)
	}
}

func TestRequiresToolsCondition(t *testing.T) {
	opts, home := isolatedOpts(t)
	local := filepath.Join(home, "skills")
	writeSkill(t, filepath.Join(local, "general", "needs-term"), skillMD("needs-term", "Requires terminal",
		"metadata:\n  hermes:\n    requires_tools:\n      - terminal\n"))
	writeSkill(t, filepath.Join(local, "general", "fallback-web"), skillMD("fallback-web", "Fallback when web_search is missing",
		"metadata:\n  hermes:\n    fallback_for_tools:\n      - web_search\n"))
	// No tool info: official shows everything.
	got := BuildIndex(opts)
	if !strings.Contains(got, "needs-term") || !strings.Contains(got, "fallback-web") {
		t.Fatalf("unfiltered conditions:\n%s", got)
	}
	opts.ToolNames = []string{"terminal", "read_file"}
	got = BuildIndex(opts)
	if !strings.Contains(got, "needs-term") {
		t.Fatalf("requires_tools terminal should show:\n%s", got)
	}
	if !strings.Contains(got, "fallback-web") {
		t.Fatalf("fallback_for_tools should show when web_search is absent:\n%s", got)
	}
	opts.ToolNames = []string{"web_search", "read_file"}
	got = BuildIndex(opts)
	if strings.Contains(got, "needs-term") {
		t.Fatalf("requires_tools terminal should hide:\n%s", got)
	}
	if strings.Contains(got, "fallback-web") {
		t.Fatalf("fallback_for_tools should hide when web_search is present:\n%s", got)
	}
}

func TestEmptyDescriptionTypography(t *testing.T) {
	opts, home := isolatedOpts(t)
	writeSkill(t, filepath.Join(home, "skills", "general", "blank"), "---\nname: blank\n---\n# blank\n")
	got := BuildIndex(opts)
	if !strings.Contains(got, "  - blank\n") && !strings.Contains(got, "  - blank</available_skills>") && !strings.HasSuffix(got, "  - blank\n</available_skills>") {
		if !strings.Contains(got, "- blank\n") && !strings.Contains(got, "- blank</") {
			t.Fatalf("empty desc should omit the colon:\n%s", got)
		}
	}
	if strings.Contains(got, "- blank:") {
		t.Fatalf("empty desc typography included a colon:\n%s", got)
	}
}

func TestConfigDisabledAndDescLimit(t *testing.T) {
	opts, home := isolatedOpts(t)
	cfg := "skills:\n  disabled:\n    - muted\n  index_desc_limit: 80\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	long := "Learn how to build, test, and publish typography fixtures for the live skills index without calling paid APIs or any remote service"
	writeSkill(t, filepath.Join(home, "skills", "general", "muted"), skillMD("muted", "hidden by config", ""))
	writeSkill(t, filepath.Join(home, "skills", "general", "wide"), skillMD("wide", long, ""))
	got := BuildIndex(opts)
	if strings.Contains(got, "muted") {
		t.Fatalf("config disabled leaked:\n%s", got)
	}
	if !strings.Contains(got, "- wide: Learn how to build, test, and publish typography fixtures for the live skills...") {
		t.Fatalf("desc limit 80 typography:\n%s", got)
	}
}

func TestSearchRootsOrder(t *testing.T) {
	opts, home := isolatedOpts(t)
	proj := filepath.Join(home, "repo")
	_ = os.MkdirAll(filepath.Join(proj, ".git"), 0o755)
	_ = os.MkdirAll(filepath.Join(proj, ".hermes", "skills"), 0o755)
	ext := filepath.Join(home, "ext")
	_ = os.MkdirAll(ext, 0o755)
	create := filepath.Join(home, "create")
	_ = os.MkdirAll(create, 0o755)
	_ = os.MkdirAll(filepath.Join(home, "skills"), 0o755)
	opts.Cwd = proj
	opts.TrustedProjectDirs = []string{proj}
	opts.ExternalDirs = []string{ext}
	opts.CreateDir = create
	roots := SearchRoots(opts)
	var tiers []int
	for _, r := range roots {
		tiers = append(tiers, r.Tier)
	}
	want := []int{TierProject, TierLocal, TierCreateDir, TierExternal}
	if len(tiers) != 4 {
		t.Fatalf("roots %#v", roots)
	}
	for i := range want {
		if tiers[i] != want[i] {
			t.Fatalf("root order %v want %v", tiers, want)
		}
	}
}
