package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func TestFindRetiredXAIRefs(t *testing.T) {
	raw := []byte(`principal:
  model: grok-4-1-fast-non-reasoning
auxiliary:
  vision:
    model: grok-4-fast-reasoning
  compression:
    model: gpt-4o-mini
delegation:
  model: grok-code-fast-1
plugins:
  image_gen:
    xai:
      model: grok-imagine-image-pro
`)
	v, err := pyval.FromYAML(raw)
	if err != nil {
		t.Fatal(err)
	}
	issues := findRetiredXAIRefs(v.(*pyval.Map))
	if len(issues) != 4 {
		t.Fatalf("got %d issues: %+v", len(issues), issues)
	}
	want := map[string]string{
		"principal.model":             "none",
		"auxiliary.vision.model":      "",
		"delegation.model":            "",
		"plugins.image_gen.xai.model": "",
	}
	for _, i := range issues {
		re, ok := want[i.path]
		if !ok {
			t.Errorf("unexpected %s", i.path)
			continue
		}
		if i.reasoningEffort != re {
			t.Errorf("%s reasoning %q want %q", i.path, i.reasoningEffort, re)
		}
		delete(want, i.path)
	}
	for k := range want {
		t.Errorf("missing %s", k)
	}
}

func TestApplyXAIMigrationRoundTrip(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.yaml")
	src := "# Hermes config (sample)\nprincipal:\n  provider: xai             # the main model\n  model: grok-4-1-fast-non-reasoning  # retiring May 15\n  temperature: 0.5\nauxiliary:\n  vision:\n    provider: xai\n    model: grok-4-fast-reasoning  # retiring\n  compression:\n    provider: openai         # not affected\n    model: gpt-4o-mini\ndelegation:\n  model: grok-code-fast-1    # retiring\n"
	if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadUser(p)
	if err != nil {
		t.Fatal(err)
	}
	issues := findRetiredXAIRefs(cfg)
	changed, backup, n, err := applyXAIMigration(p, issues, true)
	if err != nil || !changed || n != 3 {
		t.Fatalf("changed=%v n=%d backup=%q err=%v", changed, n, backup, err)
	}
	if backup == "" {
		t.Fatal("expected backup")
	}
	out, _ := os.ReadFile(p)
	if !bytes.Contains(out, []byte("grok-4.3")) || bytes.Contains(out, []byte("grok-code-fast-1")) {
		t.Fatalf("bad rewrite:\n%s", out)
	}
	if !bytes.Contains(out, []byte("# the main model")) {
		t.Fatalf("lost comment:\n%s", out)
	}
	if !bytes.Contains(out, []byte("gpt-4o-mini")) {
		t.Fatal("touched unrelated slot")
	}
}
