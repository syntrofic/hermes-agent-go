package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateNativeImporters(t *testing.T) {
	for _, agent := range []string{"claude-code", "codex", "cursor"} {
		t.Run(agent, func(t *testing.T) {
			home := oneshotHome(t)
			src := t.TempDir()
			put := func(dir, name, value string) {
				p := filepath.Join(dir, name)
				if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
					t.Fatal(e)
				}
				if e := os.WriteFile(p, []byte(value), 0600); e != nil {
					t.Fatal(e)
				}
			}
			put(home, "plugins/agent-importers/plugin.yaml", "name: agent-importers\nkind: standalone\nversion: 1.2.3\n")
			put(home, "plugins/agent-importers/__init__.py", "raise Exception('the native importer must not execute this file')\n")
			md := "AGENTS.md"
			switch agent {
			case "claude-code":
				md = "CLAUDE.md"
				put(src, "settings.json", `{"permissions":{"allow":["Bash(go test:*)"],"deny":["Bash(test-denied)"]},"mcpServers":{"one":{"command":"dummy","env":{"TOKEN":"test-should-not-leak","OTHER":"ok"}}}}`)
			case "codex":
				put(src, "config.toml", "[mcp_servers.one]\ncommand='dummy'\n[mcp_servers.one.env]\nTOKEN='test-should-not-leak'\nOTHER='ok'\n")
				put(src, "memories/test.md", "Remember extra.\n")
			case "cursor":
				put(src, "mcp.json", `{"mcpServers":{"one":{"url":"https://example.invalid","headers":{"Authorization":"test-should-not-leak","OTHER":"ok"}}}}`)
				put(src, "rules/test.mdc", "---\ndescription: omitted\n---\nRemember extra.\n")
			}
			put(src, md, "# "+md+"\n## Guidelines\n- Remember me\n")
			put(src, "skills/sample/SKILL.md", "v1")
			put(src, "skills/sample/auth.json", "test-should-not-leak")
			put(src, ".credentials.json", "test-should-not-leak")
			if code, out, se := run("migrate", agent, "--source", src, "--dry-run"); code != 0 || se != "" || !strings.Contains(out, "Import Preview") || strings.Contains(out, "test-should-not-leak") {
				t.Fatalf("preview %d %q %q", code, out, se)
			}
			if _, err := os.Stat(filepath.Join(home, "memories/MEMORY.md")); !os.IsNotExist(err) {
				t.Fatal("preview mutated memory")
			}
			if code, out, se := run("migrate", agent, "--source", src, "--yes"); code != 0 || se != "" || !strings.Contains(out, "Source registered for sync") || strings.Contains(out, "test-should-not-leak") {
				t.Fatalf("apply %d %q %q", code, out, se)
			}
			get := func(name string) string {
				data, e := os.ReadFile(filepath.Join(home, name))
				if e != nil {
					t.Fatal(e)
				}
				return string(data)
			}
			cfg := get("config.yaml")
			if strings.Contains(cfg, "test-should-not-leak") || !strings.Contains(cfg, "OTHER: ok") || !strings.Contains(cfg, "mock-model") {
				t.Fatalf("settings %s", cfg)
			}
			if agent == "claude-code" && (!strings.Contains(cfg, "go test*") || !strings.Contains(cfg, "test-denied")) {
				t.Fatalf("permissions %s", cfg)
			}
			mem := get("memories/MEMORY.md")
			if !strings.Contains(mem, "Guidelines: Remember me") || agent != "claude-code" && !strings.Contains(mem, "Remember extra.") || strings.Contains(mem, "omitted") {
				t.Fatalf("memory %q", mem)
			}
			skill := "skills/" + agent + "-imports/sample/"
			if get(skill+"SKILL.md") != "v1" {
				t.Fatal("skill missing")
			}
			if _, err := os.Stat(filepath.Join(home, skill, "auth.json")); !os.IsNotExist(err) {
				t.Fatal("imported credential store")
			}
			if code, out, se := run("import-agent", "--sync"); code != 0 || !strings.Contains(out, "already up to date") || se != "" {
				t.Fatalf("sync %d %s %s", code, out, se)
			}
			put(src, "skills/sample/SKILL.md", "v2")
			if code, out, se := run("import-agent", "--sync", "--dry-run"); code != 0 || !strings.Contains(out, "changes detected") || se != "" || get(skill+"SKILL.md") != "v1" {
				t.Fatalf("sync preview %d %s %s", code, out, se)
			}
			if code, out, se := run("import-agent", "--sync"); code != 0 || !strings.Contains(out, "1 synced") || se != "" || get(skill+"SKILL.md") != "v2" {
				t.Fatalf("sync changed %d %s %s", code, out, se)
			}
			put(home, skill+"SKILL.md", "edited")
			put(src, "skills/sample/SKILL.md", "v3")
			if code, out, se := run("import-agent", "--sync"); code != 0 || !strings.Contains(out, "modified locally") || se != "" || get(skill+"SKILL.md") != "edited" {
				t.Fatalf("preserve user changes %d %s %s", code, out, se)
			}
		})
	}
}
