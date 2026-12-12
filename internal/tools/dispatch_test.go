package tools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testEnv(t *testing.T) Env {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("alpha\nbeta\ngamma\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "hit.go"), []byte("package sub\nconst Name = \"hit\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return Env{Cwd: dir, ValidNames: DefaultOneshotNames}
}

func TestParseArgsRejectsNonObject(t *testing.T) {
	_, err := ParseArgs(`["x"]`)
	if err != InvalidArgsJSON {
		t.Fatalf("got %q", err)
	}
	_, err = ParseArgs(`not-json`)
	if err != InvalidArgsJSON {
		t.Fatalf("got %q", err)
	}
	m, err := ParseArgs(`{"path":"a"}`)
	if err != "" || m["path"] != "a" {
		t.Fatalf("%v %q", m, err)
	}
}

func TestReadFileNumberedAndMissing(t *testing.T) {
	env := testEnv(t)
	got := ReadFile(map[string]any{"path": "hello.txt"}, env)
	var m map[string]any
	if err := json.Unmarshal([]byte(got), &m); err != nil {
		t.Fatal(err, got)
	}
	content, _ := m["content"].(string)
	if !strings.Contains(content, "1|alpha") || !strings.Contains(content, "2|beta") || !strings.Contains(content, "3|gamma") {
		t.Fatalf("content %q", content)
	}
	if int(m["total_lines"].(float64)) != 3 {
		t.Fatalf("total %v", m["total_lines"])
	}
	page := ReadFile(map[string]any{"path": "hello.txt", "offset": 2, "limit": 1}, env)
	json.Unmarshal([]byte(page), &m)
	if m["content"] != "2|beta" || m["truncated"] != true {
		t.Fatalf("page %+v", m)
	}
	miss := ReadFile(map[string]any{"path": "nope.txt"}, env)
	if !strings.Contains(miss, `"error": "File not found: nope.txt"`) {
		t.Fatalf("missing %q", miss)
	}
}

func TestReadFileDirectoryListing(t *testing.T) {
	env := testEnv(t)
	got := ReadFile(map[string]any{"path": "."}, env)
	var m map[string]any
	json.Unmarshal([]byte(got), &m)
	if m["is_directory"] != true {
		t.Fatalf("%s", got)
	}
	c, _ := m["content"].(string)
	if !strings.Contains(c, "hello.txt") || !strings.Contains(c, "sub/") {
		t.Fatalf("listing %q", c)
	}
}

func TestSearchFilesContentAndNames(t *testing.T) {
	env := testEnv(t)
	got := SearchFiles(map[string]any{"pattern": "const Name", "target": "content", "file_glob": "*.go"}, env)
	var m map[string]any
	if err := json.Unmarshal([]byte(got), &m); err != nil {
		t.Fatal(err, got)
	}
	if n, _ := m["total_count"].(float64); n < 1 {
		t.Fatalf("content search %s", got)
	}
	got = SearchFiles(map[string]any{"pattern": "*.go", "target": "files"}, env)
	json.Unmarshal([]byte(got), &m)
	if files, _ := m["files"].([]any); len(files) < 1 && (m["total_count"] == nil || m["total_count"].(float64) < 1) {
		t.Fatalf("file search %s", got)
	}
}

func TestToolDescribeAndSkillsList(t *testing.T) {
	t.Setenv("HERMES_HOME", t.TempDir())
	got := ToolDescribe(map[string]any{"names": []any{"read_file"}})
	if !strings.Contains(got, `"name": "read_file"`) {
		t.Fatalf("describe %s", got)
	}
	got = SkillsList(nil)
	if !strings.Contains(got, `"skills": []`) || !strings.Contains(got, "No skills found in skills/ directory.") {
		t.Fatalf("skills %s", got)
	}
}

func TestDispatchUnimplementedAndUnknown(t *testing.T) {
	env := Env{ValidNames: append(append([]string{}, DefaultOneshotNames...), "cronjob")}
	got := Dispatch("cronjob", `{}`, env)
	if !strings.Contains(got, "not implemented yet") || !strings.Contains(got, "cronjob") {
		t.Fatalf("unimplemented %q", got)
	}
	got = Dispatch("not_a_tool", `{}`, env)
	if !strings.Contains(got, "does not exist") || !strings.Contains(got, "read_file") {
		t.Fatalf("unknown %q", got)
	}
}
