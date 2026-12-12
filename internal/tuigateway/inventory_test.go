package tuigateway

import (
	"maps"
	"os"
	"regexp"
	"slices"
	"testing"
)

func TestRemainingCoversEveryGatewayContract(t *testing.T) {
	b, err := os.ReadFile("../../docs/REMAINING.md")
	if err != nil {
		t.Fatal(err)
	}
	rows := regexp.MustCompile("(?m)^- \\[([ x])\\] tui `([^`]+)`").FindAllSubmatch(b, -1)
	seen := map[string]bool{}
	for _, row := range rows {
		m := string(row[2])
		if !HasContract(m) || seen[m] {
			t.Errorf("unknown or duplicate TUI method %s", m)
		}
		seen[m] = true
		if string(row[1]) == "x" {
			if _, ok := Lookup(m); !ok {
				t.Errorf("TUI method %s checked without handler", m)
			}
		}
	}
	for _, m := range ContractMethods() {
		if !seen[m] {
			t.Errorf("missing TUI method %s", m)
		}
	}
}

func TestRemainingAllGatewaySurfaces(t *testing.T) {
	doc, err := os.ReadFile("../../docs/REMAINING.md")
	if err != nil {
		t.Fatal(err)
	}
	for kind, names := range map[string][]string{
		"owner":     slices.Sorted(maps.Keys(catalog.Methods)),
		"namespace": catalog.Namespaces,
		"event":     catalog.Notifications,
		"request":   catalog.Requests,
	} {
		pattern := regexp.MustCompile("(?m)^- \\[[ x]\\] " + kind + " `([^`]+)`")
		got := []string{}
		for _, m := range pattern.FindAllSubmatch(doc, -1) {
			got = append(got, string(m[1]))
		}
		if !slices.Equal(got, names) {
			t.Errorf("incomplete or stale %s inventory: %v", kind, got)
		}
	}
}
