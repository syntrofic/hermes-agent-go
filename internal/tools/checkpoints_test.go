package tools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/checkpoints"
)

func TestDispatchCheckpointsCaptureBeforeWriteAndRecordLedger(t *testing.T) {
	env := p5env(t)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	canonicalWork, err := filepath.EvalSymlinks(env.Cwd)
	if err != nil {
		t.Fatal(err)
	}
	env.Cwd = canonicalWork
	if err := os.WriteFile(filepath.Join(env.Cwd, "go.mod"), []byte("module checkpoint.test\n\ngo 1.27\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m := checkpoints.New(env.HermesHome, env.Cwd, true)
	env.Checkpoints = m
	before := filepath.Join(env.Cwd, "existing.txt")
	if err := os.WriteFile(before, []byte("before\n"), 0600); err != nil {
		t.Fatal(err)
	}
	Dispatch("read_file", `{"path":"existing.txt"}`, env)
	got := Dispatch("write_file", `{"path":"existing.txt","content":"after\n"}`, env)
	if asMap(t, got)["success"] != true {
		t.Fatal(got)
	}
	rows := m.List()
	if len(rows) != 1 || rows[0].Reason != "before write_file" {
		t.Fatal(rows)
	}
	if body, err := os.ReadFile(before); err != nil || string(body) != "after\n" {
		t.Fatal(string(body), err)
	}
	r := m.Restore(rows[0].Hash, "", true)
	if !r.Success || len(r.RestoredFiles) != 1 || r.RestoredFiles[0] != "existing.txt" {
		t.Fatal(r)
	}
	if body, err := os.ReadFile(before); err != nil || string(body) != "before\n" {
		t.Fatal(string(body), err)
	}
	if err := os.WriteFile(before, []byte("after\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m.RecordResult(before, checkpoints.FileDigest(before))
	if err := os.WriteFile(before, []byte("hand edit\n"), 0600); err != nil {
		t.Fatal(err)
	}
	r = m.Restore(rows[0].Hash, "", true)
	if !r.Success || len(r.SkippedUserEdits) != 1 || r.SkippedUserEdits[0] != "existing.txt" {
		t.Fatal(r)
	}
	if body, err := os.ReadFile(before); err != nil || string(body) != "hand edit\n" {
		t.Fatal(string(body), err)
	}
}

func TestDispatchCheckpointsRecordV4AMoveAndRelativePaths(t *testing.T) {
	env := p5env(t)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	canonicalWork, err := filepath.EvalSymlinks(env.Cwd)
	if err != nil {
		t.Fatal(err)
	}
	env.Cwd = canonicalWork
	if err := os.WriteFile(filepath.Join(env.Cwd, "go.mod"), []byte("module checkpoint.test\n\ngo 1.27\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m := checkpoints.New(env.HermesHome, env.Cwd, true)
	env.Checkpoints = m
	put := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	oldPath := filepath.Join(env.Cwd, "old file.txt")
	put(oldPath, "before\n")
	patch := `{"patch":"*** Begin Patch\n*** Move File: old file.txt -> new file.txt\n*** End Patch\n"}`
	got := Dispatch("patch", patch, env)
	if asMap(t, got)["success"] != true {
		t.Fatal(got)
	}
	if body, err := os.ReadFile(filepath.Join(env.Cwd, "new file.txt")); err != nil || string(body) != "before\n" {
		t.Fatal(string(body), err)
	}
	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Fatal("old path remains", err)
	}
	got = Dispatch("patch", `{"path":"new file.txt","old_string":"before","new_string":"after"}`, env)
	if asMap(t, got)["success"] != true {
		t.Fatal(got)
	}
	rows := m.List()
	if len(rows) != 1 {
		t.Fatal(rows)
	}
	r := m.Restore(rows[0].Hash, "", true)
	if !r.Success {
		t.Fatal(r)
	}
	if body, err := os.ReadFile(oldPath); err != nil || string(body) != "before\n" {
		t.Fatal(string(body), err)
	}
	if _, err := os.Stat(filepath.Join(env.Cwd, "new file.txt")); !os.IsNotExist(err) {
		t.Fatal("new path remains", err)
	}
	env.Checkpoints = m
	write := `{"path":"new file.txt","content":"written\n"}`
	result := Dispatch("write_file", write, env)
	var receipt struct {
		ResolvedPath string `json:"resolved_path"`
	}
	if err := json.Unmarshal([]byte(result), &receipt); err != nil {
		t.Fatal(err)
	}
	if receipt.ResolvedPath != filepath.Join(env.Cwd, "new file.txt") {
		t.Fatal(receipt)
	}
}
