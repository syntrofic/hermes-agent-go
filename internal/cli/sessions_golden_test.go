package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fixtureHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	src := "../../testdata/store/sessions_fixture.db"
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "state.db"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERMES_HOME", home)
	t.Setenv("HOME", filepath.Join(home, "uh"))
	t.Setenv("TZ", "UTC")
	t.Setenv("TERM", "dumb")
	t.Setenv("NO_COLOR", "1")
	t.Setenv("LANG", "C.UTF-8")
	time.Local = time.UTC
	return home
}

func assertGoldenFile(t *testing.T, got, path string) {
	t.Helper()
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("mismatch vs %s\n--- got (%d) ---\n%s\n--- want (%d) ---\n%s", path, len(got), got, len(want), want)
	}
}

func TestSessionsListGolden(t *testing.T) {
	cases := []struct {
		name, golden string
		args         []string
	}{
		{"default", "../../testdata/golden/sessions_list_default.txt", []string{"sessions", "list"}},
		{"bare", "../../testdata/golden/sessions_list_default.txt", []string{"sessions"}},
		{"all", "../../testdata/golden/sessions_list_all.txt", []string{"sessions", "list", "--all"}},
		{"source_cli", "../../testdata/golden/sessions_list_source_cli.txt", []string{"sessions", "list", "--source", "cli"}},
		{"source_cron", "../../testdata/golden/sessions_list_source_cron.txt", []string{"sessions", "list", "--source", "cron"}},
		{"limit1", "../../testdata/golden/sessions_list_limit1.txt", []string{"sessions", "list", "--limit", "1"}},
		{"workspace", "../../testdata/golden/sessions_list_workspace.txt", []string{"sessions", "list", "--workspace", "ws-alpha"}},
		{"workspace_none", "../../testdata/golden/sessions_list_workspace_none.txt", []string{"sessions", "list", "--workspace", "nosuch"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fixtureHome(t)
			code, so, se := run(tc.args...)
			if code != 0 || se != "" {
				t.Fatalf("code=%d stderr=%q stdout=%q", code, se, so)
			}
			assertGoldenFile(t, so, tc.golden)
		})
	}
}

func TestSessionsListNoDB(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	t.Setenv("HOME", filepath.Join(home, "uh"))
	t.Setenv("TERM", "dumb")
	t.Setenv("NO_COLOR", "1")
	code, so, se := run("sessions", "list")
	if code != 0 || se != "" {
		t.Fatalf("code=%d stderr=%q", code, se)
	}
	assertGoldenFile(t, so, "../../testdata/golden/sessions_list_nodb.txt")
	if _, err := os.Stat(filepath.Join(home, "state.db")); !os.IsNotExist(err) {
		t.Errorf("list must not create state.db, err=%v", err)
	}
}

func TestSessionsExportGolden(t *testing.T) {
	fixtureHome(t)
	t.Run("alpha", func(t *testing.T) {
		code, so, se := run("sessions", "export", "-", "--session-id", "sess-alpha", "--format", "jsonl")
		if code != 0 || se != "" {
			t.Fatalf("code=%d stderr=%q so=%s", code, se, so)
		}
		assertGoldenFile(t, so, "../../testdata/golden/sessions_export_alpha.jsonl")
	})
	t.Run("all", func(t *testing.T) {
		code, so, se := run("sessions", "export", "-", "--format", "jsonl")
		if code != 0 || se != "" {
			t.Fatalf("code=%d stderr=%q", code, se)
		}
		assertGoldenFile(t, so, "../../testdata/golden/sessions_export_all.jsonl")
	})
	t.Run("missing", func(t *testing.T) {
		code, so, se := run("sessions", "export", "-", "--session-id", "does-not-exist", "--format", "jsonl")
		if code != 1 || se != "" {
			t.Fatalf("code=%d stderr=%q so=%q", code, se, so)
		}
		assertGoldenFile(t, so, "../../testdata/golden/sessions_export_missing.txt")
	})
}

func TestSessionsExportNoDB(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	t.Setenv("HOME", filepath.Join(home, "uh"))
	code, so, se := run("sessions", "export", "-", "--format", "jsonl")
	if code != 0 || se != "" {
		t.Fatalf("code=%d stderr=%q", code, se)
	}
	assertGoldenFile(t, so, "../../testdata/golden/sessions_export_nodb.txt")
	if _, err := os.Stat(filepath.Join(home, "state.db")); !os.IsNotExist(err) {
		t.Errorf("export must not create state.db")
	}
}

func TestInsightsGolden(t *testing.T) {
	t.Run("nodb", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HERMES_HOME", home)
		t.Setenv("HOME", filepath.Join(home, "uh"))
		code, so, se := run("insights")
		if code != 0 || se != "" {
			t.Fatalf("code=%d stderr=%q so=%q", code, se, so)
		}
		assertGoldenFile(t, so, "../../testdata/golden/insights_nodb.txt")
	})
	t.Run("seed_30d", func(t *testing.T) {
		fixtureHome(t)
		code, so, se := run("insights")
		if code != 0 || se != "" {
			t.Fatalf("code=%d stderr=%q so=%q", code, se, so)
		}
		assertGoldenFile(t, so, "../../testdata/golden/insights_seed_30d.txt")
	})
}

func TestLogsMissingAndTail(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	t.Setenv("HOME", filepath.Join(home, "uh"))
	t.Setenv("TERM", "dumb")
	t.Setenv("NO_COLOR", "1")
	code, so, se := run("logs")
	if code != 1 || se != "" {
		t.Fatalf("missing log code=%d stderr=%q so=%q", code, se, so)
	}
	if !strings.Contains(so, "Log file not found:") || !strings.Contains(so, "try 'hermes chat' first") {
		t.Errorf("unexpected missing-log text: %q", so)
	}
	if err := os.MkdirAll(filepath.Join(home, "logs"), 0o755); err != nil {
		t.Fatal(err)
	}
	body := "2026-01-01 00:00:00,000 INFO hermes_cli: line-one\n2026-01-01 00:00:01,000 WARNING hermes_cli: line-two\n"
	if err := os.WriteFile(filepath.Join(home, "logs", "agent.log"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	code, so, se = run("logs", "-n", "50")
	if code != 0 || se != "" {
		t.Fatalf("tail code=%d stderr=%q", code, se)
	}
	want := "--- " + home + "/logs/agent.log (last 50) ---\n" + body
	if so != want {
		t.Errorf("tail\n got %q\n want %q", so, want)
	}
}
