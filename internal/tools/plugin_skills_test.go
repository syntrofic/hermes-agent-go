package tools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
	"github.com/syntrofic/hermes-agent-go/internal/skills"
)

func TestPluginSkillsOfficial(t *testing.T) {
	env := p5env(t)
	t.Setenv("HERMES_BUNDLED_PLUGINS", "")
	t.Setenv("HOME", env.Home)
	t.Setenv("HERMES_HOME", env.HermesHome)
	var suite struct {
		Files map[string]string
		Cases []struct {
			Tool         string
			Args, Result map[string]any
		}
	}
	b, err := os.ReadFile("../../testdata/golden/oracle/plugin_skills.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &suite); err != nil {
		t.Fatal(err)
	}
	if len(suite.Cases) != 29 {
		t.Fatalf("expected 29 cases, got %d", len(suite.Cases))
	}
	for label, body := range suite.Files {
		path := filepath.Join(env.HermesHome, label)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for i, c := range suite.Cases {
		env.TaskID = argString(c.Args, "task_id", "")
		delete(c.Args, "task_id")
		args, _ := json.Marshal(c.Args)
		got := asMap(t, strings.ReplaceAll(Dispatch(c.Tool, string(args), env), env.HermesHome, "<PROFILE>"))
		if !reflect.DeepEqual(got, c.Result) {
			t.Errorf("case %d %s %s got %v want %v", i, c.Tool, args, got, c.Result)
		}
	}
	for label, body := range suite.Files {
		data, err := os.ReadFile(filepath.Join(env.HermesHome, label))
		if err != nil || string(data) != body {
			t.Errorf("read-only fixture modified %s: %v", label, err)
		}
	}
	idx := skills.BuildIndex(scanOptsFromEnv(env))
	if !strings.Contains(idx, "orbit-demo:run") || strings.Contains(idx, "orbit-demo:hidden") || strings.Contains(idx, "disabled:hidden") {
		t.Fatalf("prompt: %s", idx)
	}
}

func TestPluginSkillsBoundaries(t *testing.T) {
	env := p5env(t)
	t.Setenv("HERMES_BUNDLED_PLUGINS", "")
	dir := filepath.Join(env.HermesHome, "plugins", "memplug", "skills", "recall")
	writeP7dSkill(t, dir, "recall", "memory", "")
	call := func(name, fp string) map[string]any {
		return asMap(t, SkillView(map[string]any{"name": name, "file_path": fp}, env))
	}
	if got := call("memplug:recall", ""); got["success"] != false {
		t.Fatal(got)
	}
	p7dConfig(t, env, "memory:\n  provider: memplug\nplugins:\n  disabled: [memplug]\n")
	if got := call("memplug:recall", ""); got["success"] != false {
		t.Fatal(got)
	}
	p7dConfig(t, env, "memory:\n  provider: memplug\n")
	if got := call("memplug:recall", ""); got["success"] != true {
		t.Fatal(got)
	}
	outside := t.TempDir()
	writeP7dSkill(t, outside, "outside", "SHOULD-NOT-LEAK", "")
	if err := os.Symlink(outside, filepath.Join(filepath.Dir(dir), "escape")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "references"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "SKILL.md"), filepath.Join(dir, "references", "escape")); err != nil {
		t.Fatal(err)
	}
	if got := call("memplug:recall", ""); got["linked_files"] != nil {
		t.Fatal(got)
	}
	for _, q := range [][2]string{{"memplug:escape", ""}, {"memplug:recall", "references/escape"}, {"memplug:recall", filepath.Join(outside, "SKILL.md")}, {"memplug:../other", ""}} {
		if got := call(q[0], q[1]); got["success"] != false || got["content"] != nil {
			t.Fatal(q, got)
		}
	}
	if md := plugins.FindMemoryProviderSkillMD("memplug", "../other", env.HermesHome); md != "" {
		t.Fatal(md)
	}
}

func TestPluginSkillSlugCollisionDisabledNeighbor(t *testing.T) {
	env := p5env(t)
	t.Setenv("HERMES_BUNDLED_PLUGINS", "")
	for _, plugin := range []string{"foo.bar", "foo-bar"} {
		root := filepath.Join(env.HermesHome, "plugins", plugin)
		writeP7dSkill(t, filepath.Join(root, "skills", "workflow"), "workflow", "owned by "+plugin, "")
		if err := os.WriteFile(filepath.Join(root, "plugin.json"), []byte(`{"name":"`+plugin+`"}`), 0644); err != nil {
			t.Fatal(err)
		}
	}
	p7dConfig(t, env, "plugins:\n  enabled: [foo.bar]\n  disabled: [foo-bar]\n")
	for _, prefix := range []string{"foo-bar", plugins.PortableDataNamespace("foo.bar")} {
		got := asMap(t, SkillView(map[string]any{"name": prefix + ":workflow"}, env))
		if got["description"] != "owned by foo.bar" || got["name"] != "foo-bar:workflow" {
			t.Fatal(got)
		}
	}
	if got := plugins.FindPluginSkillMD(plugins.PortableDataNamespace("foo-bar")+":workflow", env.HermesHome); got != "" {
		t.Fatal(got)
	}
}

func TestSkillPreprocessOptInAndHubTrust(t *testing.T) {
	env := p5env(t)
	env.TaskID = "test-session"
	dir := filepath.Join(env.HermesHome, "skills", "sample")
	writeP7dSkill(t, dir, "sample", "sample", "")
	input := "${HERMES_SESSION_ID}: !`printf ok`"
	if got := preprocessSkillText(input, dir, env); got != "test-session: !`printf ok`" {
		t.Fatal(got)
	}
	p7dConfig(t, env, "skills:\n  inline_shell: true\n")
	if got := preprocessSkillText(input, dir, env); got != "test-session: ok" {
		t.Fatal(got)
	}
	restricted := env
	restricted.ValidNames = []string{"skill_view"}
	if got := preprocessSkillText(input, dir, restricted); !strings.Contains(got, "refused") {
		t.Fatal(got)
	}
	lock := filepath.Join(env.HermesHome, "skills", ".hub", "lock.json")
	if err := os.MkdirAll(filepath.Dir(lock), 0755); err != nil {
		t.Fatal(err)
	}
	for _, data := range []string{`{"installed":{"sample":{"install_path":"sample","trust_level":"community"}}}`, "{"} {
		if err := os.WriteFile(lock, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if got := preprocessSkillText(input, dir, env); got != "test-session: !`printf ok`" {
			t.Fatal(got)
		}
	}
}
