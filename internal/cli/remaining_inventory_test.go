package cli

import (
	"fmt"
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
		// A group whose subcommand is optional runs its own default when called bare
		// (e.g. `hermes profile` → status), so the bare path counts like a leaf.
		bare := sub != nil && !sub.Required && key != ""
		if reg || leaf || bare {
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

// TestRemainingCountsConsistent re-counts docs/REMAINING.md: every checkbox
// line is one unit, each "### … (N left of M)" header must match the lines
// under it, and the summary table must match each "## Gn" group and the total.
func TestRemainingCountsConsistent(t *testing.T) {
	b, err := os.ReadFile("../../docs/REMAINING.md")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(b), "\n")
	type tally struct{ open, done int }
	groups := map[string]*tally{}
	var order []string
	var group string
	var sub *tally
	var subHdr string
	var subWant [2]int
	checkSub := func() {
		if sub != nil && (sub.open != subWant[0] || sub.open+sub.done != subWant[1]) {
			t.Errorf("%s: header says %d left of %d, lines say %d left of %d", subHdr, subWant[0], subWant[1], sub.open, sub.open+sub.done)
		}
		sub = nil
	}
	table := map[string][3]int{}
	for _, ln := range lines {
		var g string
		var o, d, tot int
		if n, _ := fmtSscanf(ln, "| %s | %d | %d | %d |", &g, &o, &d, &tot); n == 4 {
			table[g] = [3]int{o, d, tot}
			continue
		}
		if n, _ := fmtSscanf(ln, "| **All** | **%d** | **%d** | **%d** |", &o, &d, &tot); n == 3 {
			table["All"] = [3]int{o, d, tot}
			continue
		}
		switch {
		case strings.HasPrefix(ln, "## G"):
			checkSub()
			group = strings.Fields(ln)[1]
			groups[group] = &tally{}
			order = append(order, group)
		case strings.HasPrefix(ln, "### "):
			checkSub()
			i := strings.LastIndex(ln, " (")
			if i < 0 {
				t.Errorf("section header without tally: %q", ln)
				continue
			}
			var l, m int
			if n, _ := fmtSscanf(ln[i:], " (%d left of %d)", &l, &m); n != 2 {
				t.Errorf("section header without tally: %q", ln)
				continue
			}
			sub, subHdr, subWant = &tally{}, ln, [2]int{l, m}
		case strings.HasPrefix(ln, "- [ ] ") || strings.HasPrefix(ln, "- [x] "):
			if group == "" {
				t.Errorf("checkbox outside a group: %q", ln)
				continue
			}
			if sub == nil {
				t.Errorf("checkbox outside a ### section: %q", ln)
			}
			if ln[3] == ' ' {
				groups[group].open++
				if sub != nil {
					sub.open++
				}
			} else {
				groups[group].done++
				if sub != nil {
					sub.done++
				}
			}
		}
	}
	checkSub()
	var allO, allD int
	for _, g := range order {
		c := groups[g]
		allO += c.open
		allD += c.done
		if got, ok := table[g]; !ok || got != [3]int{c.open, c.done, c.open + c.done} {
			t.Errorf("table row %s = %v, lines say open %d done %d", g, got, c.open, c.done)
		}
	}
	if got := table["All"]; got != [3]int{allO, allD, allO + allD} {
		t.Errorf("table total = %v, lines say open %d done %d", got, allO, allD)
	}
	if len(order) == 0 || allO+allD == 0 {
		t.Fatal("no groups parsed")
	}
	missing := 0
	for _, r := range cliInventory(t) {
		if strings.HasPrefix(r, "MISSING\t") {
			missing++
		}
	}
	listed := strings.Count(string(b), "\n- [ ] `hermes ")
	i := strings.Index(string(b), "CLI leaves that still exit 70: **")
	var stated int
	if i < 0 {
		t.Fatal("no exit-70 CLI leaf count in header")
	}
	fmtSscanf(string(b)[i:], "CLI leaves that still exit 70: **%d**", &stated)
	if stated != missing || listed != missing {
		t.Errorf("exit-70 CLI leaves: header %d, unchecked hermes lines %d, inventory %d", stated, listed, missing)
	}
}

func fmtSscanf(s, f string, a ...any) (int, error) { return fmt.Sscanf(s, f, a...) }
