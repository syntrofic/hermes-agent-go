package toolsets

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func selectionConfig(t *testing.T, body string) *pyval.Map {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	value, err := pyval.FromYAML([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	return value.(*pyval.Map)
}

func TestSelectionFoldsSessionSurfaceAndPreservesExplicitEmpty(t *testing.T) {
	t.Setenv("HERMES_TUI_TOOLSETS", "")
	cfg := selectionConfig(t, "platform_toolsets:\n  cli: [memory]\n")
	view := NewView(cfg)
	for _, tc := range []struct {
		source string
		want   []string
	}{
		{"desktop", []string{"catalog", "desktop_ui", "memory", "project"}},
		{"tui", []string{"memory", "project"}},
	} {
		got := view.ResolveSelection(cfg, tc.source, nil).Names
		if !slices.Equal(got, tc.want) {
			t.Fatalf("%s selection got %v want %v", tc.source, got, tc.want)
		}
	}
	cfg = selectionConfig(t, "platform_toolsets:\n  cli: []\n")
	for _, source := range []string{"desktop", "tui"} {
		selection := view.ResolveSelection(cfg, source, nil)
		if selection.All || len(selection.Names) != 0 {
			t.Fatalf("explicit empty widened: %+v", selection)
		}
		names, _ := view.SelectToolNames(cfg, source, nil, cfg.M)
		if len(names) != 0 {
			t.Fatalf("explicit empty exposed tools: %v", names)
		}
	}
	cfg = selectionConfig(t, "model: test\n")
	view = NewView(cfg)
	if selection := view.ResolveSelection(cfg, "desktop", nil); selection.All || len(selection.Names) == 0 {
		t.Fatalf("absent platform selection should use the platform default: %+v", selection)
	}
	t.Logf("empty cfg keys=%v raw=%#v selection=%+v", cfg.Keys, cfg.M["platform_toolsets"], view.ResolveSelection(cfg, "desktop", nil))
}

func TestSelectionOperatorPinWinsAndDisabledToolsApplyLast(t *testing.T) {
	t.Setenv("HERMES_TUI_TOOLSETS", "web,memory")
	cfg := selectionConfig(t, "platform_toolsets:\n  cli: [file]\n")
	view := NewView(cfg)
	selection := view.ResolveSelection(cfg, "desktop", nil)
	if !slices.Equal(selection.Names, []string{"memory", "web"}) {
		t.Fatalf("operator pin folded surface: %v", selection.Names)
	}
	t.Logf("operator cfg=%#v selection=%+v env=%q", cfg.M, selection, os.Getenv("HERMES_TUI_TOOLSETS"))
	names, _ := view.SelectToolNames(cfg, "desktop", nil, cfg.M)
	if slices.Contains(names, "desktop_project") || slices.Contains(names, "read_file") {
		t.Fatalf("operator pin exposed extra tools: %v", names)
	}

	cfg = selectionConfig(t, "platform_toolsets:\n  cli: [memory]\nagent:\n  disabled_toolsets: [project, desktop_ui]\ndisplay:\n  message_reactions: true\n")
	view = NewView(cfg)
	t.Setenv("HERMES_TUI_TOOLSETS", "")
	names, _ = view.SelectToolNames(cfg, "desktop", nil, cfg.M)
	if slices.Contains(names, "desktop_project") || !slices.Contains(names, "react_to_message") {
		t.Fatalf("disabled desktop_ui was not preserved or project leaked: %v", names)
	}

	t.Setenv("HERMES_TUI_TOOLSETS", "all,web")
	selection = view.ResolveSelection(cfg, "desktop", nil)
	if !selection.All {
		t.Fatalf("all did not override other pins: %+v", selection)
	}
}

func TestSelectionFiltersUnimplementedToolsAndMCPNames(t *testing.T) {
	t.Setenv("HERMES_TUI_TOOLSETS", "")
	cfg := selectionConfig(t, "platform_toolsets:\n  cli: []\nmcp_servers:\n  active:\n    command: test\n  inactive:\n    command: test\n    enabled: false\n")
	view := NewView(cfg)
	names, toolsets := view.SelectToolNames(cfg, "tui", []string{"active", "inactive", "unknown"}, cfg.M)
	if len(names) != 0 || !slices.Equal(toolsets, []string{"active"}) {
		t.Fatalf("MCP pin local=%v toolsets=%v", names, toolsets)
	}
	names, _ = view.SelectToolNames(cfg, "desktop", []string{"catalog", "desktop_ui", "project", "computer_use"}, map[string]any{"message_reactions": true})
	for _, unsupported := range []string{"manage_catalog", "setup_beat"} {
		if slices.Contains(names, unsupported) {
			t.Fatalf("unimplemented %s exposed: %v", unsupported, names)
		}
	}
	for _, supported := range []string{"desktop_project", "desktop_preview", "react_to_message", "computer_use"} {
		if !slices.Contains(names, supported) {
			t.Fatalf("desktop tool %s missing: %v", supported, names)
		}
	}
}
