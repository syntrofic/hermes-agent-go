package tools

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/skills"
)

func writeP7dSkill(t *testing.T, dir, name, desc, extra string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "---\nname: " + name + "\ndescription: " + desc + "\n"
	if extra != "" {
		body += extra
		if !strings.HasSuffix(extra, "\n") {
			body += "\n"
		}
	}
	body += "---\n# " + name + "\n" + desc + "\nfixture skill — not a real capability.\n"
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func p7dConfig(t *testing.T, env Env, yaml string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(env.HermesHome, "config.yaml"), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
}

func scanOpts(env Env) skills.ScanOpts {
	return scanOptsFromEnv(env)
}

func indexAndView(t *testing.T, env Env, name, wantSnippet string) {
	t.Helper()
	idx := skills.BuildIndex(scanOpts(env))
	if !strings.Contains(idx, "- "+name+":") && !strings.Contains(idx, "- "+name+"\n") {
		t.Fatalf("live index missing %s:\n%s", name, idx)
	}
	got := SkillView(map[string]any{"name": name}, env)
	m := asMap(t, got)
	if m["success"] != true {
		t.Fatalf("view %s: %s", name, got)
	}
	content, _ := m["content"].(string)
	if !strings.Contains(content, wantSnippet) {
		t.Fatalf("view %s content missing %q: %s", name, wantSnippet, got)
	}
}

func TestSkillViewAndManageShareLiveRoots(t *testing.T) {
	env := p5env(t)
	local := filepath.Join(env.HermesHome, "skills")
	ext := filepath.Join(env.HermesHome, "external-skills")
	create := filepath.Join(env.HermesHome, "created-skills")
	proj := filepath.Join(env.Cwd, "repo")
	if err := os.MkdirAll(filepath.Join(proj, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeP7dSkill(t, filepath.Join(local, "general", "local-skill"), "local-skill", "From the local profile dir", "")
	writeP7dSkill(t, filepath.Join(ext, "vendor", "ext-skill"), "ext-skill", "From external_dirs", "")
	writeP7dSkill(t, filepath.Join(create, "general", "new-skill"), "new-skill", "From create_dir", "")
	writeP7dSkill(t, filepath.Join(proj, ".hermes", "skills", "general", "proj-only"), "proj-only", "Trusted project skill", "")
	writeP7dSkill(t, filepath.Join(local, "general", "shared"), "shared", "Local copy of shared", "")
	writeP7dSkill(t, filepath.Join(proj, ".hermes", "skills", "general", "shared"), "shared", "Project copy of shared", "")

	p7dConfig(t, env, "skills:\n  external_dirs:\n    - "+ext+"\n  create_dir: "+create+"\n  trusted_project_dirs:\n    - "+proj+"\n")
	env.Cwd = proj
	env.SkillQuarantine = func(string) bool { return false } // safe/caution

	indexAndView(t, env, "local-skill", "From the local profile dir")
	indexAndView(t, env, "ext-skill", "From external_dirs")
	indexAndView(t, env, "new-skill", "From create_dir")
	indexAndView(t, env, "proj-only", "Trusted project skill")

	idx := skills.BuildIndex(scanOpts(env))
	if !strings.Contains(idx, "- shared: [project] Project copy of shared") {
		t.Fatalf("project copy should win the index:\n%s", idx)
	}
	got := SkillView(map[string]any{"name": "shared"}, env)
	m := asMap(t, got)
	if m["success"] != true || !strings.Contains(m["content"].(string), "Project copy of shared") {
		t.Fatalf("view shared should load the project copy: %s", got)
	}

	// User-directed skill_manage may edit external_dirs and create_dir, but official
	// find omits project roots — a project-only skill is not found for mutation.
	patched := "---\nname: ext-skill\ndescription: Edited external typography fixture\n---\n# ext-skill\nedited-external\n"
	got = SkillManage(map[string]any{"action": "edit", "name": "ext-skill", "content": patched}, env)
	if asMap(t, got)["success"] != true {
		t.Fatalf("edit external: %s", got)
	}
	got = SkillView(map[string]any{"name": "ext-skill"}, env)
	if !strings.Contains(asMap(t, got)["content"].(string), "edited-external") {
		t.Fatalf("external edit not visible: %s", got)
	}

	got = SkillManage(map[string]any{"action": "edit", "name": "proj-only", "content": patched}, env)
	err, _ := asMap(t, got)["error"].(string)
	if !strings.Contains(err, "Skill 'proj-only' not found in active profile") {
		t.Fatalf("project skill must not be writable via skill_manage: %s", got)
	}
	// The project file itself must be unchanged.
	raw, rerr := os.ReadFile(filepath.Join(proj, ".hermes", "skills", "general", "proj-only", "SKILL.md"))
	if rerr != nil || !strings.Contains(string(raw), "Trusted project skill") {
		t.Fatalf("project skill was mutated")
	}

	// Official find of "shared" hits the local directory-name first (manage roots
	// skip project), so an edit changes the local copy, not the project one.
	localPatch := "---\nname: shared\ndescription: Edited local typography fixture\n---\n# shared\nedited-local-shared\n"
	got = SkillManage(map[string]any{"action": "edit", "name": "shared", "content": localPatch}, env)
	if asMap(t, got)["success"] != true {
		t.Fatalf("edit local shared: %s", got)
	}
	raw, _ = os.ReadFile(filepath.Join(local, "general", "shared", "SKILL.md"))
	if !strings.Contains(string(raw), "edited-local-shared") {
		t.Fatalf("local shared not edited")
	}
	raw, _ = os.ReadFile(filepath.Join(proj, ".hermes", "skills", "general", "shared", "SKILL.md"))
	if !strings.Contains(string(raw), "Project copy of shared") || strings.Contains(string(raw), "edited-local-shared") {
		t.Fatalf("project shared was mutated")
	}
}

func TestSkillViewUntrustedAndQuarantinedProject(t *testing.T) {
	env := p5env(t)
	proj := filepath.Join(env.Cwd, "repo")
	if err := os.MkdirAll(filepath.Join(proj, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeP7dSkill(t, filepath.Join(env.HermesHome, "skills", "general", "local-skill"), "local-skill", "Local only", "")
	writeP7dSkill(t, filepath.Join(proj, ".hermes", "skills", "general", "untrusted"), "untrusted", "Should not load", "")
	env.Cwd = proj

	idx := skills.BuildIndex(scanOpts(env))
	if strings.Contains(idx, "untrusted") {
		t.Fatalf("untrusted project leaked into index:\n%s", idx)
	}
	got := SkillView(map[string]any{"name": "untrusted"}, env)
	if asMap(t, got)["error"] != skills.NotFoundMessage("untrusted") {
		t.Fatalf("untrusted view typography: %s", got)
	}

	p7dConfig(t, env, "skills:\n  trusted_project_dirs:\n    - "+proj+"\n")
	// Fail-closed: missing scanner quarantines, so the skill is not in the index
	// and an explicit view returns official quarantine typography.
	env.SkillQuarantine = nil
	idx = skills.BuildIndex(scanOpts(env))
	if strings.Contains(idx, "untrusted") {
		t.Fatalf("quarantined skill leaked into index:\n%s", idx)
	}
	got = SkillView(map[string]any{"name": "untrusted"}, env)
	m := asMap(t, got)
	if m["error"] != skills.QuarantinedMessage("untrusted") {
		t.Fatalf("quarantine typography: %s", got)
	}
	if m["hint"] != skills.QuarantineHint {
		t.Fatalf("quarantine hint: %s", got)
	}
	if m["success"] != false {
		t.Fatalf("quarantined view must fail: %s", got)
	}
}

func TestSkillManageCreatesInCreateDir(t *testing.T) {
	env := p5env(t)
	create := filepath.Join(env.HermesHome, "created-skills")
	p7dConfig(t, env, "skills:\n  create_dir: "+create+"\n")
	// Official create_dir is used even before the directory exists.
	content := "---\nname: fleet-skill\ndescription: Created in create_dir\n---\n# fleet-skill\nbody\n"
	got := SkillManage(map[string]any{"action": "create", "name": "fleet-skill", "content": content, "category": "general"}, env)
	m := asMap(t, got)
	if m["success"] != true {
		t.Fatalf("create: %s", got)
	}
	want := filepath.Join(create, "general", "fleet-skill", "SKILL.md")
	if _, err := os.Stat(want); err != nil {
		t.Fatalf("expected create_dir path %s: %v (got %s)", want, err, got)
	}
	if _, err := os.Stat(filepath.Join(env.HermesHome, "skills", "general", "fleet-skill", "SKILL.md")); err == nil {
		t.Fatal("create landed in the local skills dir despite create_dir")
	}
	indexAndView(t, env, "fleet-skill", "Created in create_dir")
}

func TestSkillViewPlatformDisabledAndEnvBypass(t *testing.T) {
	env := p5env(t)
	local := filepath.Join(env.HermesHome, "skills")
	writeP7dSkill(t, filepath.Join(local, "general", "win-only"), "win-only", "Windows only", "platforms:\n  - windows\n")
	writeP7dSkill(t, filepath.Join(local, "general", "muted"), "muted", "User disabled", "")
	writeP7dSkill(t, filepath.Join(local, "general", "kanban-only"), "kanban-only", "Kanban worker only", "environments:\n  - kanban\n")
	writeP7dSkill(t, filepath.Join(local, "general", "visible"), "visible", "Always listed", "")
	p7dConfig(t, env, "skills:\n  disabled:\n    - muted\n")

	idx := skills.BuildIndex(scanOpts(env))
	if !strings.Contains(idx, "- visible:") {
		t.Fatalf("visible missing:\n%s", idx)
	}
	for _, hide := range []string{"win-only", "muted", "kanban-only"} {
		if strings.Contains(idx, hide) {
			t.Fatalf("%s should not be in the offer-time index:\n%s", hide, idx)
		}
	}
	indexAndView(t, env, "visible", "Always listed")

	got := SkillView(map[string]any{"name": "win-only"}, env)
	m := asMap(t, got)
	if m["error"] != skills.PlatformMessage("win-only") {
		t.Fatalf("platform typography: %s", got)
	}
	if m["readiness_status"] != skills.PlatformUnsupported {
		t.Fatalf("readiness_status: %s", got)
	}

	got = SkillView(map[string]any{"name": "muted"}, env)
	if asMap(t, got)["error"] != skills.DisabledMessage("muted") {
		t.Fatalf("disabled typography: %s", got)
	}

	// Explicit load bypasses the offer-time environments: gate.
	got = SkillView(map[string]any{"name": "kanban-only"}, env)
	if asMap(t, got)["success"] != true || !strings.Contains(asMap(t, got)["content"].(string), "Kanban worker only") {
		t.Fatalf("environments gate should be bypassed on view: %s", got)
	}
}

func TestSkillViewExternalWhenLocalDirMissing(t *testing.T) {
	env := p5env(t)
	ext := filepath.Join(env.HermesHome, "external-skills")
	writeP7dSkill(t, filepath.Join(ext, "vendor", "ext-skill"), "ext-skill", "External only", "")
	p7dConfig(t, env, "skills:\n  external_dirs:\n    - "+ext+"\n")
	if _, err := os.Stat(filepath.Join(env.HermesHome, "skills")); err == nil {
		t.Fatal("local skills dir should be absent for this fixture")
	}
	indexAndView(t, env, "ext-skill", "External only")
	got := SkillView(map[string]any{"name": "ext-skill"}, env)
	if asMap(t, got)["path"] != "ext-skill/SKILL.md" {
		t.Fatalf("external path typography: %s", got)
	}
}

func TestSkillViewPluginQualified(t *testing.T) {
	env := p5env(t)
	// Fallthrough: unknown plugin → locate category/skill under skills/
	os.MkdirAll(filepath.Join(env.HermesHome, "skills", "acme", "widget"), 0o755)
	writeP7dSkill(t, filepath.Join(env.HermesHome, "skills", "acme", "widget"), "widget", "Acme widget skill", "")
	got := SkillView(map[string]any{"name": "acme:widget"}, env)
	m := asMap(t, got)
	if m["success"] != true {
		t.Fatalf("fallthrough category/skill: %s", got)
	}
	if !strings.Contains(fmt.Sprint(m["content"]), "Acme widget skill") && !strings.Contains(fmt.Sprint(m["description"]), "Acme widget") {
		// content is full SKILL.md
		if !strings.Contains(fmt.Sprint(m["content"]), "widget") {
			t.Fatalf("expected local skill content: %s", got)
		}
	}

	// Invalid namespace chars
	got = SkillView(map[string]any{"name": "bad ns:x"}, env)
	if !strings.Contains(asMap(t, got)["error"].(string), "Invalid namespace") {
		t.Fatalf("invalid ns: %s", got)
	}

	// Enabled plugin skill via filesystem registry
	plug := filepath.Join(env.HermesHome, "plugins", "demo-plug")
	os.MkdirAll(filepath.Join(plug, "skills", "hello"), 0o755)
	os.WriteFile(filepath.Join(plug, "plugin.yaml"), []byte("name: demo-plug\nversion: 0.1.0\ndescription: d\n"), 0o644)
	os.WriteFile(filepath.Join(plug, "skills", "hello", "SKILL.md"), []byte("---\nname: hello\ndescription: Plugin hello\n---\n# Hello from plugin\n"), 0o644)
	os.WriteFile(filepath.Join(env.HermesHome, "config.yaml"), []byte("plugins:\n  enabled:\n    - demo-plug\n"), 0o644)

	got = SkillView(map[string]any{"name": "demo-plug:hello"}, env)
	m = asMap(t, got)
	if m["success"] != true {
		t.Fatalf("plugin skill view: %s", got)
	}
	if m["name"] != "demo-plug:hello" {
		t.Fatalf("qualified name: %s", got)
	}
	if !strings.Contains(fmt.Sprint(m["content"]), "Hello from plugin") {
		t.Fatalf("content: %s", got)
	}
	if !strings.Contains(fmt.Sprint(m["content"]), "Bundle context") {
		t.Fatalf("missing bundle banner: %s", got)
	}
	if m["readiness_status"] != "available" {
		t.Fatalf("readiness: %s", got)
	}

	// Plugin exists but skill missing
	got = SkillView(map[string]any{"name": "demo-plug:missing"}, env)
	err := asMap(t, got)["error"].(string)
	if !strings.Contains(err, "not found in plugin") {
		t.Fatalf("missing skill in plugin: %s", got)
	}

	// skill_manage still rejects colon names via validateSkillName
	got = SkillManage(map[string]any{"action": "edit", "name": "plugin:demo", "content": "x"}, env)
	err, _ = asMap(t, got)["error"].(string)
	if !strings.Contains(err, "Invalid skill name") {
		t.Fatalf("manage colon name: %s", got)
	}
}

func TestSkillViewMemoryProviderFilesystemLazy(t *testing.T) {
	env := p5env(t)
	// memory.provider = memplug; skills under user plugins/memplug/skills (no Python load)
	os.WriteFile(filepath.Join(env.HermesHome, "config.yaml"), []byte("memory:\n  provider: memplug\n"), 0o644)
	dir := filepath.Join(env.HermesHome, "plugins", "memplug", "skills", "recall")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: recall\ndescription: TESTONLY memory skill\n---\n\n# Recall\n"), 0o644)

	got := SkillView(map[string]any{"name": "memplug:recall"}, env)
	m := asMap(t, got)
	if m["success"] != true {
		t.Fatalf("memory provider fs skill: %s", got)
	}
	if m["name"] != "memplug:recall" {
		t.Fatalf("name: %s", got)
	}
	if !strings.Contains(fmt.Sprint(m["content"]), "Recall") {
		t.Fatalf("content: %s", got)
	}
}
