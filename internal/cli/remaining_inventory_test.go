package cli

import (
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/argparse"
)

// cliInventory returns "handler\tpath" / "MISSING\tpath" rows for every
// registered handler and every leaf command of the argparse tree.
func cliInventory(t *testing.T) []string {
	t.Helper()
	root, err := Root()
	if err != nil {
		t.Fatal(err)
	}
	var rows []string
	var walk func(p *argparse.Parser, path []string)
	walk = func(p *argparse.Parser, path []string) {
		var sub *argparse.Action
		for _, a := range p.Actions {
			if a.Kind == "_SubParsersAction" {
				sub = a
			}
		}
		key := strings.Join(path, " ")
		_, reg := handlers[key]
		leaf := sub == nil || sub.Dest == argparse.SuppressStr
		if reg || leaf {
			st := "MISSING"
			if reg {
				st = "handler"
			}
			rows = append(rows, st+"\t"+key)
		}
		if leaf {
			return
		}
		seen := map[string]bool{}
		for _, c := range sub.Choices {
			sp := sub.Subparser(c)
			if sp == nil || seen[sp.Name] {
				continue
			}
			seen[sp.Name] = true
			walk(sp, append(append([]string{}, path...), sp.Name))
		}
	}
	walk(root, nil)
	sort.Strings(rows)
	return rows
}

// TestRemainingInventory writes the inventory consumed by scripts/gen_remaining.py.
func TestRemainingInventory(t *testing.T) {
	rows := cliInventory(t)
	if out := os.Getenv("HERMES_INVENTORY_OUT"); out != "" {
		if err := os.WriteFile(out, []byte(strings.Join(rows, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestRemainingListsEveryUnimplementedCLIPath keeps docs/REMAINING.md honest:
// every CLI leaf without a handler (exit 70) must be listed unchecked, and a
// path with a handler must not stay listed unchecked.
func TestRemainingListsEveryUnimplementedCLIPath(t *testing.T) {
	b, err := os.ReadFile("../../docs/REMAINING.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := string(b)
	for _, r := range cliInventory(t) {
		st, path, _ := strings.Cut(r, "\t")
		line := "- [ ] `hermes " + path + "`\n"
		switch {
		case st == "MISSING" && !strings.Contains(doc, line):
			t.Errorf("REMAINING.md does not list exit-70 path %q", path)
		case st == "handler" && path != "" && strings.Contains(doc, line):
			t.Errorf("REMAINING.md still lists %q as missing but it has a handler", path)
		}
	}
}
