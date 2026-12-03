package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/argparse"
)

// TestHelpGolden compares every parser's format_help() with the --help output
// captured from the original Python hermes (COLUMNS=100).
func TestHelpGolden(t *testing.T) {
	for _, w := range []struct{ cols, dir string }{{"100", "cli-help"}, {"80", "cli-help-80"}, {"60", "cli-help-60"}} {
		w := w
		t.Run("cols"+w.cols, func(t *testing.T) { helpGolden(t, w.cols, w.dir) })
	}
}

func helpGolden(t *testing.T, cols, dir string) {
	t.Setenv("COLUMNS", cols)
	root, err := Root()
	if err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob("../../testdata/golden/" + dir + "/*.txt")
	if len(files) < 400 {
		t.Fatalf("expected golden help files, got %d", len(files))
	}
	pass, fail := 0, 0
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".txt")
		var path []string
		if name != "ROOT" {
			path = strings.Split(name, "__")
		}
		p := find(root, path)
		if p == nil {
			t.Errorf("%s: parser not found", name)
			fail++
			continue
		}
		want, _ := os.ReadFile(f)
		got := p.FormatHelp()
		if got != string(want) {
			fail++
			if fail <= 5 {
				t.Errorf("%s: help mismatch\n--- want\n%s\n--- got\n%s", name, want, got)
			}
			continue
		}
		pass++
	}
	t.Logf("help golden: %d pass, %d fail of %d", pass, fail, len(files))
	if fail > 0 {
		t.Fatalf("%d/%d help pages differ", fail, len(files))
	}
}

func find(root *argparse.Parser, path []string) *argparse.Parser {
	cur := root
	for _, n := range path {
		var next *argparse.Parser
		for _, a := range cur.Actions {
			if sp := a.Subparser(n); sp != nil {
				next = sp
				break
			}
		}
		if next == nil {
			return nil
		}
		cur = next
	}
	return cur
}
