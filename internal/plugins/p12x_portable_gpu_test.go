package plugins_test

import (
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestPortableRequiresGPURejectsAMD(t *testing.T) {
	dir := writePortableMCP(t, "gpu-amd", map[string]any{
		"worker": map[string]any{"type": "stdio", "command": "python"},
	}, map[string]any{
		"worker": map[string]any{
			"requires": map[string]any{"gpu": "amd"},
		},
	})
	rep := plugins.ValidatePluginDir(dir)
	out := plugins.FormatValidate(rep)
	if rep.OK() || !strings.Contains(out, "requires.gpu must be one of ['nvidia']") {
		t.Fatalf("want gpu reject, OK=%v out=%q", rep.OK(), out)
	}
}

func TestPortableRequiresGPUNvidiaAvailability(t *testing.T) {
	dir := writePortableMCP(t, "gpu-ok", map[string]any{
		"worker": map[string]any{"type": "stdio", "command": "python"},
	}, map[string]any{
		"worker": map[string]any{
			"requires": map[string]any{"gpu": "nvidia"},
		},
	})
	rep := plugins.ValidatePluginDir(dir)
	var detail string
	for _, c := range rep.Checks {
		if c.Name == "server availability: worker" {
			detail = c.Detail
		}
	}
	// Default host GPU class is unknown → official pass → no_requirements for gpu-only.
	if detail != "no_requirements" {
		t.Fatalf("want no_requirements (unknown GPU pass), got %q OK=%v", detail, rep.OK())
	}
}
