package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func unsetOptionalEnv(t *testing.T) {
	t.Helper()
	// Import cycle: list is large; unset the names most likely to leak, plus a sweep
	// of common CI keys. The full catalog is wiped via process range below.
	for _, e := range os.Environ() {
		name, _, _ := strings.Cut(e, "=")
		switch name {
		case "HERMES_HOME", "HERMES_PROFILE", "HERMES_MANAGED_DIR", "HOME", "PATH", "TERM", "NO_COLOR",
			"USER", "LANG", "LC_ALL", "PWD", "TMPDIR", "EDITOR", "VISUAL", "SHELL", "GOROOT", "GOPATH",
			"GOCACHE", "GOMODCACHE", "GOTOOLCHAIN", "GOFLAGS":
			continue
		}
		// Drop optional/credential-shaped names so config check/migrate goldens stay clean.
		if strings.HasSuffix(name, "_API_KEY") || strings.HasSuffix(name, "_TOKEN") ||
			strings.HasSuffix(name, "_SECRET") || strings.HasSuffix(name, "_BASE_URL") ||
			strings.HasSuffix(name, "_KEY") || name == "HF_TOKEN" || name == "WHATSAPP_ENABLED" ||
			name == "WHATSAPP_ALLOWED_USERS" || name == "SLACK_ALLOWED_USERS" {
			t.Cleanup(func(n string) func() {
				v, ok := os.LookupEnv(n)
				return func() {
					if ok {
						os.Setenv(n, v)
					}
				}
			}(name))
			os.Unsetenv(name)
		}
	}
}

func p2cHome(t *testing.T, seed bool, extraYAML string, dotenv string) string {
	t.Helper()
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "uh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if seed {
		b, err := os.ReadFile("../../testdata/config/seed.yaml")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, "config.yaml"), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if extraYAML != "" {
		if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(extraYAML), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if dotenv != "" {
		if err := os.WriteFile(filepath.Join(home, ".env"), []byte(dotenv), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HERMES_HOME", home)
	t.Setenv("HOME", filepath.Join(home, "uh"))
	t.Setenv("TERM", "dumb")
	t.Setenv("NO_COLOR", "1")
	os.Unsetenv("OPENROUTER_API_KEY")
	os.Unsetenv("TERMINAL_TIMEOUT")
	os.Unsetenv("HERMES_TEST_MODEL")
	os.Unsetenv("HERMES_MODEL_API_KEY")
	return home
}

func assertFileGolden(t *testing.T, got, goldenPath string) {
	t.Helper()
	want, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("mismatch vs %s\ngot %d bytes want %d\n--- got ---\n%s\n--- want ---\n%s",
			goldenPath, len(got), len(want), got, want)
	}
}

func TestConfigCheckGolden(t *testing.T) {
	unsetOptionalEnv(t)
	cases := []struct {
		name, golden string
		setup        func(t *testing.T) string
	}{
		{"seed", "../../testdata/golden/config_check_seed.txt", func(t *testing.T) string {
			return p2cHome(t, true, "", "")
		}},
		{"missing", "../../testdata/golden/config_check_missing.txt", func(t *testing.T) string {
			return p2cHome(t, false, "", "")
		}},
		{"current", "../../testdata/golden/config_check_current.txt", func(t *testing.T) string {
			b, _ := os.ReadFile("../../testdata/config/seed.yaml")
			return p2cHome(t, false, string(b)+"\n_config_version: 56\n", "")
		}},
		{"with_key", "../../testdata/golden/config_check_with_key.txt", func(t *testing.T) string {
			return p2cHome(t, true, "", "OPENROUTER_API_KEY=sk-or-test123456\n")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.setup(t)
			code, so, se := run("config", "check")
			if code != 0 || se != "" {
				t.Fatalf("code=%d stderr=%q", code, se)
			}
			assertFileGolden(t, so, tc.golden)
		})
	}
}

func TestConfigMigrateGolden(t *testing.T) {
	unsetOptionalEnv(t)
	t.Run("seed", func(t *testing.T) {
		home := p2cHome(t, true, "", "")
		old := runStdin
		runStdin = strings.NewReader("")
		defer func() { runStdin = old }()
		code, so, se := run("config", "migrate")
		if code != 0 || se != "" {
			t.Fatalf("code=%d stderr=%q", code, se)
		}
		// Paths don't appear in migrate stdout.
		assertFileGolden(t, so, "../../testdata/golden/config_migrate_seed.txt")
		got, err := os.ReadFile(filepath.Join(home, "config.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		seed, _ := os.ReadFile("../../testdata/config/seed.yaml")
		want := strings.TrimRight(string(seed), "\n") + "\n_config_version: 56\n"
		if string(got) != want {
			t.Errorf("stamped yaml differs:\n got:\n%s\n want:\n%s", got, want)
		}
	})
	t.Run("current", func(t *testing.T) {
		b, _ := os.ReadFile("../../testdata/config/seed.yaml")
		p2cHome(t, false, string(b)+"\n_config_version: 56\n", "")
		old := runStdin
		runStdin = strings.NewReader("")
		defer func() { runStdin = old }()
		code, so, se := run("config", "migrate")
		if code != 0 || se != "" {
			t.Fatalf("code=%d stderr=%q", code, se)
		}
		assertFileGolden(t, so, "../../testdata/golden/config_migrate_current.txt")
	})
}

func TestConfigSetRouteGuardGolden(t *testing.T) {
	home := p2cHome(t, true, "", "")
	code, so, se := run("config", "set", "model.provider", "openrouter")
	if code != 0 || se != "" {
		t.Fatalf("code=%d stderr=%q so=%q", code, se, so)
	}
	norm := strings.ReplaceAll(so, home, "{HOME}")
	want := "✓ Set model.provider = openrouter in {HOME}/config.yaml\n" +
		"⚠ model.base_url (http://127.0.0.1:18080/v1) was set under custom and still applies to openrouter — requests go there. If it is not openrouter's endpoint: `hermes config unset model.base_url` (and model.api_mode).\n"
	if norm != want {
		t.Errorf("stdout\n got %q\n want %q", norm, want)
	}
	got, _ := os.ReadFile(filepath.Join(home, "config.yaml"))
	if !strings.Contains(string(got), "provider: openrouter") {
		t.Errorf("provider not updated")
	}
	if !strings.Contains(string(got), "base_url: http://127.0.0.1:18080/v1") {
		t.Errorf("base_url should have been kept")
	}
}

func TestConfigSetSecretRefGolden(t *testing.T) {
	home := p2cHome(t, true, "", "")
	code, so, se := run("config", "set", "model.api_key", "sk-test-secret")
	if code != 0 || se != "" {
		t.Fatalf("code=%d stderr=%q so=%q", code, se, so)
	}
	norm := strings.ReplaceAll(so, home, "{HOME}")
	want := "  (secret saved to .env as HERMES_MODEL_API_KEY; config.yaml stores the reference ${HERMES_MODEL_API_KEY})\n" +
		"✓ Set model.api_key = ${HERMES_MODEL_API_KEY} in {HOME}/config.yaml\n"
	if norm != want {
		t.Errorf("stdout\n got %q\n want %q", norm, want)
	}
	got, _ := os.ReadFile(filepath.Join(home, "config.yaml"))
	if !strings.Contains(string(got), "api_key: ${HERMES_MODEL_API_KEY}") {
		t.Errorf("yaml missing ref:\n%s", got)
	}
	envb, err := os.ReadFile(filepath.Join(home, ".env"))
	if err != nil {
		t.Fatal(err)
	}
	if string(envb) != "HERMES_MODEL_API_KEY=sk-test-secret\n" && !strings.Contains(string(envb), "HERMES_MODEL_API_KEY=sk-test-secret") {
		t.Errorf("dotenv %q", envb)
	}
	st, _ := os.Stat(filepath.Join(home, ".env"))
	if st.Mode().Perm() != 0o600 {
		t.Errorf("dotenv mode %o", st.Mode().Perm())
	}
}

func TestConfigEditCreatesExample(t *testing.T) {
	home := p2cHome(t, false, "", "")
	ed := filepath.Join(home, "editor.sh")
	if err := os.WriteFile(ed, []byte("#!/bin/sh\nprintf '\\n# editor-touched\\n' >> \"$1\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EDITOR", ed)
	t.Setenv("VISUAL", "should-not-use")
	code, so, se := run("config", "edit")
	if code != 0 || se != "" {
		t.Fatalf("code=%d stderr=%q so=%q", code, se, so)
	}
	norm := strings.ReplaceAll(so, home, "{HOME}")
	want := "Created {HOME}/config.yaml\nOpening {HOME}/config.yaml in {HOME}/editor.sh...\n"
	if norm != want {
		t.Errorf("stdout\n got %q\n want %q", norm, want)
	}
	got, err := os.ReadFile(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(got), "# Hermes Agent CLI Configuration\n") {
		t.Errorf("expected example template, first 80: %q", got[:min(80, len(got))])
	}
	if !strings.HasSuffix(string(got), "# editor-touched\n") {
		t.Errorf("editor did not append, tail: %q", got[max(0, len(got)-40):])
	}
}

func TestMoaPresetsAuthoritative(t *testing.T) {
	p2cHome(t, false, "moa:\n  presets:\n    onlymine:\n      enabled: true\n", "")
	code, so, se := run("config", "get", "moa.presets")
	if code != 0 || se != "" {
		t.Fatalf("code=%d stderr=%q so=%q", code, se, so)
	}
	want := "onlymine:\n  enabled: true\n"
	if so != want {
		t.Errorf("got %q want %q", so, want)
	}
}

func TestManagedOverlay(t *testing.T) {
	home := p2cHome(t, false, "model:\n  default: user-model\n", "")
	mdir := t.TempDir()
	if err := os.WriteFile(filepath.Join(mdir, "config.yaml"), []byte("model:\n  default: managed-model\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERMES_MANAGED_DIR", mdir)
	code, so, se := run("config", "get", "model.default")
	if code != 0 || se != "" {
		t.Fatalf("code=%d stderr=%q so=%q", code, se, so)
	}
	if strings.TrimSpace(so) != "managed-model" {
		t.Errorf("got %q", so)
	}
	// set of a pinned key is refused
	code, so, se = run("config", "set", "model.default", "nope")
	if code == 0 {
		t.Fatalf("expected refusal, got success %q", so)
	}
	_ = home
}
