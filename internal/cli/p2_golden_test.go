package cli

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

type p2Row struct {
	Name     string            `json:"name"`
	Args     []string          `json:"args"`
	Setup    string            `json:"setup"`
	ExtraEnv map[string]string `json:"extra_env"`
	Code     int               `json:"code"`
	Stdout   string            `json:"stdout"`
	Stderr   string            `json:"stderr"`
	YAML     string            `json:"yaml"`
	Dotenv   string            `json:"dotenv"`
}

func TestP2CLIGolden(t *testing.T) {
	f, err := os.Open("../../testdata/golden/p2_cli.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	seed, err := os.ReadFile("../../testdata/config/seed.yaml")
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	n := 0
	for sc.Scan() {
		var r p2Row
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		n++
		t.Run(r.Name, func(t *testing.T) {
			home := t.TempDir()
			if err := os.MkdirAll(filepath.Join(home, "uh"), 0o755); err != nil {
				t.Fatal(err)
			}
			if r.Setup == "setup_expand" {
				if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("model:\n  default: ${HERMES_TEST_MODEL}\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.WriteFile(filepath.Join(home, "config.yaml"), seed, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(home, ".env"), []byte("OPENROUTER_API_KEY=sk-or-test123456\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			os.Unsetenv("OPENROUTER_API_KEY")
			os.Unsetenv("TERMINAL_TIMEOUT")
			os.Unsetenv("HERMES_TEST_MODEL")
			t.Setenv("HERMES_HOME", home)
			t.Setenv("HOME", filepath.Join(home, "uh"))
			t.Setenv("TERM", "dumb")
			t.Setenv("NO_COLOR", "1")
			for k, v := range r.ExtraEnv {
				t.Setenv(k, v)
			}
			code, so, se := run(r.Args...)
			norm := func(s string) string { return strings.ReplaceAll(s, home, "{HOME}") }
			gotYAML := ""
			if b, err := os.ReadFile(filepath.Join(home, "config.yaml")); err == nil {
				gotYAML = norm(string(b))
			}
			gotEnv := ""
			if b, err := os.ReadFile(filepath.Join(home, ".env")); err == nil {
				gotEnv = norm(string(b))
			}
			if code != r.Code || norm(so) != r.Stdout || norm(se) != r.Stderr || gotYAML != r.YAML || gotEnv != r.Dotenv {
				t.Errorf("mismatch code py=%d go=%d", r.Code, code)
				if norm(so) != r.Stdout {
					t.Errorf("stdout want %q got %q", r.Stdout, norm(so))
				}
				if norm(se) != r.Stderr {
					t.Errorf("stderr want %q got %q", r.Stderr, norm(se))
				}
				if gotYAML != r.YAML {
					t.Errorf("yaml differs")
				}
				if gotEnv != r.Dotenv {
					t.Errorf("dotenv want %q got %q", r.Dotenv, gotEnv)
				}
			}
		})
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if n != 16 {
		t.Fatalf("expected 16 golden rows, got %d", n)
	}
}

func TestConfigShowGolden(t *testing.T) {
	seed, err := os.ReadFile("../../testdata/config/seed.yaml")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("../../testdata/golden/config_show.txt")
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), seed, 0o644); err != nil {
		t.Fatal(err)
	}
	os.Unsetenv("OPENROUTER_API_KEY")
	t.Setenv("HERMES_HOME", home)
	t.Setenv("TERM", "dumb")
	t.Setenv("NO_COLOR", "1")
	code, so, se := run("config", "show")
	if code != 0 || se != "" {
		t.Fatalf("code=%d stderr=%q", code, se)
	}
	got := normalizeShow(so, home)
	if got != string(want) {
		t.Errorf("config show differs:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestProfileFlag(t *testing.T) {
	root := t.TempDir()
	work := filepath.Join(root, "profiles", "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "config.yaml"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "config.yaml"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERMES_HOME", root)
	t.Setenv("TERM", "dumb")
	t.Setenv("NO_COLOR", "1")

	code, so, se := run("-p", "work", "config", "path")
	if code != 0 || strings.TrimSpace(so) != filepath.Join(work, "config.yaml") || se != "" {
		t.Fatalf("path: %d %q %q", code, so, se)
	}
	code, _, se = run("-p", "Work Bot", "config", "path")
	if code != 2 || !strings.Contains(se, "'Work Bot' is not a valid profile name") {
		t.Fatalf("invalid: %d %q", code, se)
	}
	code, _, se = run("-p", "missing", "config", "path")
	if code != 1 || !strings.Contains(se, "Profile 'missing' does not exist") {
		t.Fatalf("missing: %d %q", code, se)
	}
	// sticky active_profile
	if err := os.WriteFile(filepath.Join(root, "active_profile"), []byte("work\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, so, se = run("config", "path")
	if code != 0 || strings.TrimSpace(so) != filepath.Join(work, "config.yaml") {
		t.Fatalf("sticky: %d %q %q", code, so, se)
	}
}

func TestVersionLines(t *testing.T) {
	code, so, se := run("--version")
	if code != 0 || se != "" {
		t.Fatalf("%d %q", code, se)
	}
	for _, prefix := range []string{
		"Hermes Agent v0.23.6 (2026.9.24) · stable · local a6d60eda2aa6",
		"Install directory: ",
		"Install method: binary",
		"Go: ",
	} {
		if !strings.Contains(so, prefix) {
			t.Errorf("missing %q in %q", prefix, so)
		}
	}
	if strings.Contains(so, "Python:") {
		t.Errorf("unexpected Python line in Go --version")
	}
}

func normalizeShow(s, home string) string {
	s = strings.ReplaceAll(s, home, "{HOME}")
	s = regexp.MustCompile(`(?m)^  Install:      .*$`).ReplaceAllString(s, "  Install:      PLACEHOLDER")
	return s
}
