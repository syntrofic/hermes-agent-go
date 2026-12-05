package server

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func TestSchemaMemoryEntryPointTypography(t *testing.T) {
	srv := startLoopback(t)
	base := "http://" + srv.Addr()
	altHome := seedFixtureProfile(t, fixtureProfileName)
	if err := os.WriteFile(filepath.Join(altHome, "config.yaml"), []byte("memory:\n  provider: \"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	site := t.TempDir()
	dist := filepath.Join(site, "testonly-pipmem-0.1.dist-info")
	if err := os.MkdirAll(dist, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dist, "METADATA"), []byte(
		"Metadata-Version: 2.1\nName: testonly-pipmem\nVersion: 0.1\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	// Official shape: group header + name = module[:attr]. Values are never imported.
	if err := os.WriteFile(filepath.Join(dist, "entry_points.txt"), []byte(
		"[console_scripts]\nignored = ignored.mod:main\n\n"+
			"[hermes_agent.memory_providers]\n"+
			"testonly-pipmem = testonly_pipmem_pkg:register\n"+
			"testonly-pipmem-b = testonly_pipmem_b\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	// A second dist with a different group must not leak into memory.provider.
	other := filepath.Join(site, "testonly-other-0.1.dist-info")
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "entry_points.txt"), []byte(
		"[hermes_agent.plugins]\ntestonly-plugin = testonly_plugin:register\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PYTHONPATH", site)
	t.Setenv("VIRTUAL_ENV", "")
	t.Setenv("HERMES_ENABLE_PROJECT_PLUGINS", "")

	code, body := get(t, base+"/api/config/schema?profile="+fixtureProfileName, nil)
	if code != 200 {
		t.Fatalf("schema typography %d", code)
	}
	mem := schemaMemoryOptions(t, body)
	if !containsString(mem, "testonly-pipmem") || !containsString(mem, "testonly-pipmem-b") {
		t.Fatalf("memory entry-point typography: %v", mem)
	}
	if containsString(mem, "testonly-plugin") || containsString(mem, "ignored") {
		t.Fatalf("non-memory entry points must not invent options: %v", mem)
	}

	// Without PYTHONPATH, process-home schema stays the frozen P10o snapshot.
	t.Setenv("PYTHONPATH", "")
	code, body = get(t, base+"/api/config/schema", nil)
	if code != 200 {
		t.Fatalf("process schema %d", code)
	}
	if !bytes.Equal(body, officialConfigSchemaJSON) {
		t.Fatal("P10o frozen schema typography drifted")
	}
}

func TestSchemaMemoryEntryPointSymlinkEscapeRefused(t *testing.T) {
	srv := startLoopback(t)
	base := "http://" + srv.Addr()
	altHome := seedFixtureProfile(t, fixtureProfileName)
	if err := os.WriteFile(filepath.Join(altHome, "config.yaml"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	site := t.TempDir()
	outside := t.TempDir()
	escapeDist := filepath.Join(outside, "escape-0.1.dist-info")
	if err := os.MkdirAll(escapeDist, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(escapeDist, "entry_points.txt"), []byte(
		"[hermes_agent.memory_providers]\ntestonly-escape = escape_pkg\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(site, "escape-0.1.dist-info")
	if err := os.Symlink(escapeDist, link); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PYTHONPATH", site)
	t.Setenv("VIRTUAL_ENV", "")
	code, body := get(t, base+"/api/config/schema?profile="+fixtureProfileName, nil)
	if code != 200 {
		t.Fatalf("schema typography %d", code)
	}
	mem := schemaMemoryOptions(t, body)
	if containsString(mem, "testonly-escape") {
		t.Fatal("symlink-escaped dist-info must not invent memory providers")
	}
}

func TestSchemaTTSHasNoPipEntryPointGroup(t *testing.T) {
	// Official TTS overlay uses the in-process registry, not a pip EP group.
	// A forged hermes_agent.tts_providers group must not invent tts.provider options.
	srv := startLoopback(t)
	base := "http://" + srv.Addr()
	altHome := seedFixtureProfile(t, fixtureProfileName)
	if err := os.WriteFile(filepath.Join(altHome, "config.yaml"), []byte("tts:\n  provider: edge\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	site := t.TempDir()
	dist := filepath.Join(site, "testonly-tts-0.1.dist-info")
	if err := os.MkdirAll(dist, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dist, "entry_points.txt"), []byte(
		"[hermes_agent.tts_providers]\ntestonly-voice-ep = testonly_voice:register\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PYTHONPATH", site)
	t.Setenv("VIRTUAL_ENV", "")

	code, body := get(t, base+"/api/config/schema?profile="+fixtureProfileName, nil)
	if code != 200 {
		t.Fatalf("schema typography %d", code)
	}
	root, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	fields, _ := root.(*pyval.Map).Get("fields")
	officialFields, _, err := loadOfficialSchemaFields()
	if err != nil {
		t.Fatal(err)
	}
	tts := fieldOptions(t, fields.(*pyval.Map), "tts.provider")
	want := schemaSelectOptions(officialFields, "tts.provider")
	// Current provider "edge" is already in frozen options; no EP name invented.
	if containsString(tts, "testonly-voice-ep") {
		t.Fatalf("TTS pip EP group must not invent options: %v", tts)
	}
	if !stringListEqual(tts, want) && !(len(tts) >= len(want) && stringListEqual(tts[:len(want)], want)) {
		// edge is already in want; options should equal frozen when no command providers.
		if !stringListEqual(tts, want) {
			t.Fatalf("tts.provider typography drifted: %v want %v", tts, want)
		}
	}
}
