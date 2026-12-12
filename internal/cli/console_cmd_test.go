package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	commandconsole "github.com/syntrofic/hermes-agent-go/internal/console"
)

func TestConsoleOracle(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("HERMES_HOME", root)
	b, err := os.ReadFile("../console/testdata/repl.json")
	if err != nil {
		t.Fatal(err)
	}
	var rows [][2]json.RawMessage
	if err := json.Unmarshal(b, &rows); err != nil {
		t.Fatal(err)
	}
	engine := commandconsole.Engine{Home: root, Run: runConsoleCommand}
	for _, row := range rows {
		var line string
		var want commandconsole.Result
		if err := json.Unmarshal(row[0], &line); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(row[1], &want); err != nil {
			t.Fatal(err)
		}
		got := engine.Execute(context.Background(), line, false)
		if got != want {
			t.Errorf("%q: got %.240q %s, want %.240q %s", line, got.Output, got.Status, want.Output, want.Status)
		}
	}
}
func TestConsoleLocal(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("HERMES_HOME", root)
	var so, se bytes.Buffer
	c := &Ctx{Stdin: strings.NewReader("config path\nsessions list\nhistory\nconfig set model.default dummy\n"), Stdout: &so, Stderr: &se}
	if rc := cmdConsole(c); rc != 1 || so.String() != filepath.Join(root, "config.yaml")+"\nNo sessions found.\n1: config path\n2: sessions list\n" || se.String() != "Confirmation required: Update Hermes configuration?\n" {
		t.Fatal(rc, so.String(), se.String())
	}
	if _, err := os.Stat(filepath.Join(root, "config.yaml")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	e := commandconsole.Engine{Home: root, Run: runConsoleCommand}
	for _, line := range []string{"profile alias", "profile --help create", "doctor --fix", "status --deep", "config path ignored", "logs --follow", "sessions list --limit 0", "config set test abc | echo"} {
		if got := e.Execute(context.Background(), line, false); got.Status != "error" && line != "profile --help create" {
			t.Error(line, got)
		}
	}
	if res := e.Execute(context.Background(), "version", false); res.Status != "ok" || !strings.Contains(res.Output, "Hermes Agent") {
		t.Error(res)
	}
	if res := e.Execute(context.Background(), "config set display.skin default", true); res.Status != "ok" {
		t.Error(res)
	}
	if b, err := os.ReadFile(filepath.Join(root, "config.yaml")); err != nil || !strings.Contains(string(b), "skin: default") {
		t.Error(string(b), err)
	}
}
