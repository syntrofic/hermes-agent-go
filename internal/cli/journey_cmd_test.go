package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/learning"
)

func TestJourneyLocal(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HERMES_HOME", root)
	t.Setenv("HOME", root)
	t.Setenv("HERMES_BUNDLED_SKILLS", filepath.Join(root, "builtin"))
	if code, out, err := run("journey", "list"); code != 0 || out != "No learning yet.\n" || err != "" {
		t.Fatal(code, out, err)
	}
	if err := os.MkdirAll(filepath.Join(root, "memories"), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "memories", "USER.md")
	if err := os.WriteFile(path, []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	code, out, err := run("journey", "--json")
	var g learning.Graph
	if code != 0 || err != "" || json.Unmarshal([]byte(out), &g) != nil || len(g.Nodes) != 1 {
		t.Fatal(code, out, err)
	}
	id := g.Nodes[0].ID
	for _, args := range [][]string{{"journey", "list"}, {"-z", "/journey list"}, {"-z", "/learning list"}, {"-z", "/memory-graph list"}} {
		if code, out, err := run(args...); code != 0 || err != "" || !strings.Contains(out, id+"  ◆ abc") {
			t.Fatal(args, code, out, err)
		}
	}
	if code, out, err := run("journey", "--width", "77", "--reveal", "0.5", "--no-color"); code != 0 || err != "" || !strings.Contains(out, "1/1 revealed · 50%") {
		t.Fatal(code, out, err)
	}
	editor := filepath.Join(root, "fake editor")
	if err := os.WriteFile(editor, []byte("#!/bin/sh\nprintf 'edited' > \"$1\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EDITOR", "'"+editor+"'")
	if code, out, err := run("journey", "edit", id); code != 0 || err != "" || out != "  updated memory in USER.md\n" {
		t.Fatal(code, out, err)
	}
	if code, out, err := run("journey", "delete", id, "--yes"); code != 1 || err != "" || !strings.Contains(out, "stale") {
		t.Fatal(code, out, err)
	}
	if code, out, err := run("journey", "delete", "memory:profile:0", "-y"); code != 0 || err != "" || out != "  deleted memory from USER.md\n" {
		t.Fatal(code, out, err)
	}
	if b, err := os.ReadFile(path); err != nil || len(b) > 0 {
		t.Fatal(string(b), err)
	}
}
