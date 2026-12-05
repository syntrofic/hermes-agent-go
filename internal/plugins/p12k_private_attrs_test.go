package plugins_test

import (
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestPrivateAttributeFindingsWarn(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-privattr", map[string]string{
		"__init__.py": "obj._acquire_path_permit()\n",
	})
	hits := plugins.PrivateAttributeFindings(dir)
	if len(hits) != 1 || !strings.Contains(hits[0], "__init__.py:1") ||
		!strings.Contains(hits[0], "obj._acquire_path_permit") {
		t.Fatalf("%#v", hits)
	}
	rep := plugins.ValidatePluginDir(dir)
	warn := false
	for _, w := range rep.Warnings {
		if strings.Contains(w, "private core attribute access") &&
			strings.Contains(w, "obj._acquire_path_permit") {
			warn = true
		}
	}
	if !warn {
		t.Fatalf("warn missing: %#v", rep.Warnings)
	}
	// warn never fails validate for this alone (may still fail other checks — ensure attr is warn)
	for _, c := range rep.Checks {
		if c.Name == "private core attribute access" {
			t.Fatalf("must warn not check: %#v", c)
		}
	}
}

func TestPrivateAttributeSelfExcluded(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-privattr-self", map[string]string{
		"__init__.py": "self._acquire_path_permit()\n",
	})
	if hits := plugins.PrivateAttributeFindings(dir); len(hits) != 0 {
		t.Fatalf("self excluded: %#v", hits)
	}
}

func TestPrivateAttributeOwnDefExcluded(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-privattr-own", map[string]string{
		"__init__.py": "def _acquire_path_permit(self):\n    pass\nobj._acquire_path_permit()\n",
	})
	if hits := plugins.PrivateAttributeFindings(dir); len(hits) != 0 {
		t.Fatalf("own def excluded: %#v", hits)
	}
}

func TestPrivateAttributeClsExcluded(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-privattr-cls", map[string]string{
		"__init__.py": "cls._acquire_path_permit()\n",
	})
	if hits := plugins.PrivateAttributeFindings(dir); len(hits) != 0 {
		t.Fatalf("cls excluded: %#v", hits)
	}
}

func TestPrivateAttributeUnknownClean(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-privattr-clean", map[string]string{
		"__init__.py": "obj._testonly_not_in_core_harvest()\n",
	})
	if hits := plugins.PrivateAttributeFindings(dir); len(hits) != 0 {
		t.Fatalf("%#v", hits)
	}
}

func TestPrivateAttributeTruncatesExpr(t *testing.T) {
	longRecv := "very_long_receiver_name_for_truncation_test_aaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	dir := writeCorePluginFixed(t, "testonly-privattr-trunc", map[string]string{
		"__init__.py": longRecv + "._acquire_path_permit()\n",
	})
	hits := plugins.PrivateAttributeFindings(dir)
	if len(hits) != 1 {
		t.Fatalf("%#v", hits)
	}
	// "<rel>:<line> " prefix then expr ≤80
	parts := strings.SplitN(hits[0], " ", 2)
	if len(parts) != 2 || len(parts[1]) > 80 {
		t.Fatalf("expr not truncated: %q", hits[0])
	}
}

func TestPrivateAttributeNoSecretEcho(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-privattr-nosec", map[string]string{
		"__init__.py": "obj._acquire_path_permit('TESTONLY-not-a-real-secret')\n",
	})
	out := plugins.FormatValidate(plugins.ValidatePluginDir(dir))
	if strings.Contains(out, "TESTONLY-not-a-real-secret") {
		t.Fatalf("must not echo call args: %q", out)
	}
}

func TestPrivateAttributeEmbeddedSetLoaded(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-privattr-set", map[string]string{
		"__init__.py": "x = 1\n",
	})
	// ensure harvest includes a removed-store name and a handle name
	hits := plugins.PrivateAttributeFindings(writeCorePluginFixed(t, "testonly-privattr-set2", map[string]string{
		"__init__.py": "a._acquire_path_permit()\nb._active_clause()\n",
	}))
	joined := strings.Join(hits, "\n")
	if !strings.Contains(joined, "_acquire_path_permit") || !strings.Contains(joined, "_active_clause") {
		t.Fatalf("embedded set incomplete: %#v", hits)
	}
	_ = dir
}
