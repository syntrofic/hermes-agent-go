package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPluginsBareWithoutTerminalIsReadOnly(t *testing.T) {
	h := oneshotHome(t)
	old := runStdin
	runStdin = strings.NewReader("")
	t.Cleanup(func() { runStdin = old })
	before, _ := os.ReadFile(filepath.Join(h, "config.yaml"))
	code, so, se := run("plugins")
	if code != 0 || so != "Interactive mode requires a terminal.\n" || se != "" {
		t.Fatalf("exit %d out=%q err=%q", code, so, se)
	}
	if after, _ := os.ReadFile(filepath.Join(h, "config.yaml")); string(after) != string(before) {
		t.Fatalf("bare plugins must not write config.yaml: %q", after)
	}
}
