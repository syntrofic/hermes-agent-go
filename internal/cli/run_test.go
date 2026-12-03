package cli

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func run(args ...string) (int, string, string) {
	var o, e bytes.Buffer
	c := Run(args, &o, &e)
	return c, o.String(), e.String()
}

func TestUnknownCommand(t *testing.T) {
	c, _, e := run("stat")
	if c != 2 || e != "hermes: 'stat' is not a `hermes` command.\nDid you mean: status?\nRun `hermes --help` to see all commands.\n" {
		t.Fatalf("got %d %q", c, e)
	}
}

func TestHelpExit0(t *testing.T) {
	c, o, _ := run("cron", "--help")
	if c != 0 || !strings.HasPrefix(o, "usage: hermes cron") {
		t.Fatalf("got %d %q", c, o)
	}
}

func TestVersionFirstLine(t *testing.T) {
	c, o, _ := run("--version")
	if c != 0 || !strings.HasPrefix(o, "Hermes Agent v0.23.6 (2026.9.24) · stable · local a6d60eda2aa6\n") {
		t.Fatalf("got %d %q", c, o)
	}
}

func TestCompletionGolden(t *testing.T) {
	for _, sh := range []string{"bash", "zsh", "fish"} {
		want, err := os.ReadFile("../../testdata/golden/completion." + sh + ".txt")
		if err != nil {
			t.Fatal(err)
		}
		c, o, _ := run("completion", sh)
		if c != 0 || o != string(want) {
			t.Errorf("completion %s differs (code %d, %d vs %d bytes)", sh, c, len(o), len(want))
		}
	}
	// default shell is bash
	want, _ := os.ReadFile("../../testdata/golden/completion.bash.txt")
	if _, o, _ := run("completion"); o != string(want) {
		t.Errorf("default completion differs")
	}
}
