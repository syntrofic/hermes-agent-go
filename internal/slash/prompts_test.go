package slash

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommandPromptOracle(t *testing.T) {
	var cases map[string]string
	raw, err := os.ReadFile("testdata/prompt_sha256.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) != 8 {
		t.Fatal(len(cases))
	}
	for key, digest := range cases {
		name := strings.TrimSuffix(key, "_default")
		arg := "  review\nthen write  "
		if name != key {
			arg = ""
		}
		var text *string
		if name == "merge" {
			s := "# Local\n@@NOTE@@"
			text = &s
			name = "init"
		}
		got := renderPrompt(name, arg, "/workspace/测试", text)
		if fmt.Sprintf("%x", sha256.Sum256([]byte(got))) != digest {
			t.Errorf("prompt drift: %s", key)
		}
	}
}
func TestCommandPromptScope(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	notes := filepath.Join(a, "AGENTS.md")
	if err := os.WriteFile(notes, []byte("\ufeff# Other project\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(b, "AGENTS.md")
	if err := os.Symlink(notes, link); err != nil {
		t.Fatal(err)
	}
	env := &Env{WorkingDir: a, SessionCWD: func() string { return b }}
	r := Dispatch("/init test notes", env)
	if !strings.Contains(r.Prompt, b) || strings.Contains(r.Prompt, "Other project") || !strings.HasSuffix(r.Prompt, "test notes") {
		t.Fatal(r.Output)
	}
	env.SessionCWD = func() string { return filepath.Join(b, "missing") }
	if !strings.Contains(Dispatch("/init", env).Prompt, "<<<EXISTING_AGENTS_MD\n# Other project\n\nEXISTING_AGENTS_MD") {
		t.Fatal("merge path")
	}
}
