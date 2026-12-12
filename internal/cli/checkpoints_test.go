package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/checkpoints"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/slash"
)

func TestTurnOptionsPassesCheckpoints(t *testing.T) {
	c := &Ctx{Args: map[string]any{"checkpoints": true}}
	if !turnOptions(c, "hello", "").Checkpoints {
		t.Fatal("--checkpoints did not reach OneshotOpts")
	}
}

func TestSlashRollbackListsDiffsAndRestores(t *testing.T) {
	root := t.TempDir()
	work := filepath.Join(root, "project")
	if err := os.MkdirAll(work, 0700); err != nil {
		t.Fatal(err)
	}
	work, err := filepath.EvalSymlinks(work)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", root)
	t.Setenv("HERMES_HOME", filepath.Join(root, ".hermes"))
	t.Setenv("TERMINAL_CWD", work)
	file := filepath.Join(work, "a.txt")
	if err := os.WriteFile(file, []byte("before\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m := checkpoints.New(home.Dir(), work, true)
	if _, err := m.Capture("baseline"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("after\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c := &Ctx{Args: map[string]any{"checkpoints": true}, Stdout: &strings.Builder{}, Stderr: &strings.Builder{}}
	env := buildSlashEnv(c)
	if env.CheckpointManager.Dir != work {
		t.Fatalf("checkpoint directory = %q, want %q", env.CheckpointManager.Dir, work)
	}
	var out strings.Builder
	c.Stdout = &out
	if code := runSlashQuery(c, "/rollback", env); code != 0 || !strings.Contains(out.String(), "Checkpoints for "+work) {
		t.Fatal(code, out.String())
	}
	out.Reset()
	if code := runSlashQuery(c, "/rollback diff 1", env); code != 0 || !strings.Contains(out.String(), "+after") {
		t.Fatal(code, out.String())
	}
	out.Reset()
	if code := runSlashQuery(c, "/rollback 1 a.txt", env); code != 0 || !strings.Contains(out.String(), "Restored a.txt") {
		t.Fatal(code, out.String())
	}
	if body, err := os.ReadFile(file); err != nil || string(body) != "before\n" {
		t.Fatal(string(body), err)
	}
}

func TestSlashRollbackDisabledMessage(t *testing.T) {
	env := buildSlashEnv(&Ctx{Args: map[string]any{}})
	res := slash.Dispatch("/rollback", env)
	if res.Output == "" || !strings.Contains(res.Output, "hermes --checkpoints") {
		t.Fatal(res)
	}
}
