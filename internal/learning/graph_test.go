package learning

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fixture struct {
	Files  map[string]string
	Graph  json.RawMessage
	Frames map[string]string
}

func setup(t *testing.T) (string, fixture) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HERMES_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("HERMES_BUNDLED_SKILLS", filepath.Join(dir, "builtin"))
	b, err := os.ReadFile("testdata/journey.json")
	if err != nil {
		t.Fatal(err)
	}
	var f fixture
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	for name, text := range f.Files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		ts := time.Unix(1773187200, 0)
		if err := os.Chtimes(path, ts, ts); err != nil {
			t.Fatal(err)
		}
	}
	return dir, f
}
func TestGraphOracle(t *testing.T) {
	dir, f := setup(t)
	canonical := func(raw []byte) string {
		var x any
		if err := json.Unmarshal(raw, &x); err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(x)
		return string(b)
	}
	raw, _ := json.Marshal(Build(dir))
	want, got := canonical(f.Graph), canonical(raw)
	if want != got {
		for i := 0; i < min(len(want), len(got)); i++ {
			if want[i] != got[i] {
				t.Fatalf("byte %d: got %.180s, expected %.180s", i, got[i:], want[i:])
			}
		}
		t.Fatal("size mismatch")
	}
}
func TestChangedMemoryIDs(t *testing.T) {
	dir, _ := setup(t)
	cards := Build(dir).Nodes[2:]
	if val, err := Lookup(dir, "memory:profile:2"); err != nil || !strings.HasSuffix(val.Content, "end") {
		t.Fatal(val, err)
	}
	if _, err := Mutate(dir, cards[0].ID, nil); err != nil {
		t.Fatal(err)
	}
	updated := "修改了"
	if _, err := Mutate(dir, cards[1].ID, &updated); err != nil {
		t.Fatal(err)
	}
	if _, err := Mutate(dir, cards[1].ID, nil); err != stale {
		t.Fatal(err)
	}
	if val, err := Lookup(dir, "memory:memory:0"); err != nil || val.Content != updated {
		t.Fatal(val, err)
	}
	if _, err := Mutate(dir, cards[2].ID, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := Lookup(dir, cards[2].ID); err != stale {
		t.Fatal(err)
	}
	if _, err := Mutate(dir, "memory:bad:1", nil); err == nil {
		t.Fatal("bad id accepted")
	}
	huge := strings.Repeat("甲", 2201)
	if _, err := Mutate(dir, "memory:memory:0", &huge); err == nil || !strings.Contains(err.Error(), "2,201/2,200") {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "memories", "MEMORY.md")
	if err := os.WriteFile(path, []byte(huge), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Mutate(dir, "memory:memory:0", &updated); err == nil || !strings.Contains(err.Error(), "snapshot") {
		t.Fatal(err)
	}
	if _, err := Mutate(dir, "memory:memory:0", nil); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(path + ".bak.*")
	if len(files) != 2 {
		t.Fatal(files)
	}
	for _, name := range files {
		if b, err := os.ReadFile(name); err != nil || string(b) != huge {
			t.Fatal(err)
		}
	}
}
func TestLearningSkillMutation(t *testing.T) {
	dir, _ := setup(t)
	if _, err := Mutate(dir, "beta-task", nil); err == nil || !strings.Contains(err.Error(), "pinned") {
		t.Fatal(err)
	}
	text := "---\nname: alpha-task\ndescription: Update this\n---\nchanged body\n"
	if _, err := Mutate(dir, "alpha-task", &text); err != nil {
		t.Fatal(err)
	}
	if v, err := Lookup(dir, "alpha-task"); err != nil || v.Content != text {
		t.Fatal(v, err)
	}
	if _, err := Mutate(dir, "alpha-task", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "skills", ".archive", "alpha-task", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
}
func TestFramesOracle(t *testing.T) {
	dir, f := setup(t)
	g := Build(dir)
	for k, v := range map[string]float64{"1.0": 1, "0.5": .5} {
		if got := g.Frame(90, 30, v, false); got != f.Frames[k] {
			t.Fatalf("frame %s differs\n%q\n%q", k, got, f.Frames[k])
		}
	}
}
func TestStructuredFramesOracle(t *testing.T) {
	dir, _ := setup(t)
	raw, err := os.ReadFile("testdata/frames.json")
	if err != nil {
		t.Fatal(err)
	}
	norm := func(b []byte) string {
		var v any
		if err := json.Unmarshal(b, &v); err != nil {
			t.Fatal(err)
		}
		out, _ := json.Marshal(v)
		return string(out)
	}
	data, err := json.Marshal(Build(dir).Frames(61, 14, 3))
	if err != nil {
		t.Fatal(err)
	}
	want, got := norm(raw), norm(data)
	if want != got {
		for i := 0; i < min(len(want), len(got)); i++ {
			if want[i] != got[i] {
				t.Fatalf("byte %d: got %.105s, expected %.105s", i, got[i:], want[i:])
			}
		}
		t.Fatal(len(want), len(got))
	}
}
