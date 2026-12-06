package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestV4AUpdateAddDelete(t *testing.T) {
	env := p5env(t)
	path := filepath.Join(env.Cwd, "v4a.txt")
	if err := os.WriteFile(path, []byte("alpha\nbeta\ngamma\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	body := strings.Join([]string{
		"*** Begin Patch",
		"*** Update File: v4a.txt",
		"@@ beta @@",
		" alpha",
		"-beta",
		"+BETA",
		" gamma",
		"*** Add File: created_v4a.txt",
		"+hello",
		"+world",
		"*** End Patch",
		"",
	}, "\n")
	got := Patch(map[string]any{"patch": body}, env)
	m := asMap(t, got)
	if m["success"] != true {
		t.Fatalf("%s", got)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "alpha\nBETA\ngamma\n" {
		t.Fatalf("updated %q err=%v", data, err)
	}
	created, err := os.ReadFile(filepath.Join(env.Cwd, "created_v4a.txt"))
	if err != nil || string(created) != "hello\nworld" {
		t.Fatalf("created %q err=%v", created, err)
	}

	del := "*** Begin Patch\n*** Delete File: created_v4a.txt\n*** End Patch\n"
	got = Patch(map[string]any{"patch": del}, env)
	if asMap(t, got)["success"] != true {
		t.Fatalf("delete %s", got)
	}
	if _, err := os.Stat(filepath.Join(env.Cwd, "created_v4a.txt")); !os.IsNotExist(err) {
		t.Fatalf("still exists: %v", err)
	}
}

func TestParseV4AMove(t *testing.T) {
	ops, err := parseV4APatch("*** Begin Patch\n*** Move File: a.txt -> b.txt\n*** End Patch\n")
	if err != "" || len(ops) != 1 || ops[0].Operation != v4aMove || ops[0].NewPath != "b.txt" {
		t.Fatalf("ops=%+v err=%q", ops, err)
	}
}
