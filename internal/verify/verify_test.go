package verify

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testHome(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("HERMES_HOME", filepath.Join(root, ".hermes"))
	t.Setenv("HERMES_VERIFY_ON_STOP", "0")
	return root
}

func TestVerifyRunnerOutputAndFailure(t *testing.T) {
	root := testHome(t)
	t.Setenv("OPENAI_API_KEY", "TESTONLY")
	r := recipe("fixture", "custom")
	r.Bootstrap = []string{"printf 'out'; printf 'err' >&2; printf '%s' \"$OPENAI_API_KEY\""}
	r.Build = []string{"printf '编译'; exit 3"}
	r.Test = []string{"touch must-not-run"}
	r.Start = ptr("touch start-must-not-run")
	opts := Options{PhaseTimeout: 3 * time.Second, Phases: []string{"start", "test", "build", "bootstrap"}}
	got := Run(context.Background(), root, r, opts)
	if got.OK || got.Readiness != nil || len(got.Phases) != 2 || got.Phases[0].Output != "outerr" || got.Phases[1].Output != "编译" || *got.Phases[1].ExitCode != 3 {
		t.Fatalf("%+v", got)
	}
	if first(root, "must-not-run", "start-must-not-run") != "" {
		t.Fatal("continued after failure")
	}
	opts.Phases = []string{"test"}
	r.Test = []string{"printf 'before'; sleep 15"}
	opts.PhaseTimeout = 200 * time.Millisecond
	got = Run(context.Background(), root, r, opts)
	if got.OK || len(got.Phases) != 1 || !got.Phases[0].TimedOut || got.Phases[0].ExitCode != nil || got.Phases[0].Output != "before" || got.Phases[0].Duration > 5 {
		t.Fatalf("timeout %+v", got)
	}
	var buf tailBuffer
	text := strings.Repeat("a🙂\r\n", 20000)
	for i := 0; i < len(text); i += 47 {
		buf.Write([]byte(text[i:min(i+47, len(text))]))
	}
	want := []rune(strings.ReplaceAll(text, "\r\n", "\n"))
	if buf.String() != string(want[len(want)-tailChars:]) {
		t.Fatal("UTF-8 tail")
	}
}

func TestVerifyStartPollAndTeardown(t *testing.T) {
	root := testHome(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ready" {
			t.Error(r.URL)
		}
		w.WriteHeader(503)
	}))
	defer server.Close()
	port := server.Listener.Addr().(*net.TCPAddr).Port
	r := recipe("fixture", "custom")
	r.Start = ptr("exec sleep 90")
	r.Readiness = "/ready"
	start := time.Now()
	got := Run(context.Background(), root, r, Options{ReadyTimeout: 3 * time.Second, Port: port})
	if !got.OK || got.Readiness == nil || !got.Readiness.Ready || *got.Readiness.StatusCode != 503 || got.Readiness.URL != server.URL+"/ready" || time.Since(start) > 5*time.Second {
		t.Fatalf("%+v", got.Readiness)
	}
	if partial := Run(context.Background(), root, r, Options{SkipStart: true}); !partial.OK || partial.Readiness != nil {
		t.Fatalf("%+v", partial)
	}
}

func TestVerifyComposeKeepsExistingWorkloads(t *testing.T) {
	root := testHome(t)
	t.Setenv("PATH", root)
	r := recipe("compose", "compose")
	r.Build = []string{"printf danger >changed"}
	for _, tc := range []struct{ script, msg string }{
		{"printf 'foo\\nbar\\n'", "running container(s): foo, bar"},
		{"printf 'first\\nno access\\n' >&2; exit 2", "failed (exit 2): no access"},
	} {
		script := "#!/bin/sh\n[ \"$*\" = 'compose ps --status running --format {{.Name}}' ] || exit 42\n" + tc.script + "\n"
		if err := os.WriteFile(filepath.Join(root, "docker"), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		got := Run(context.Background(), root, r, Options{PhaseTimeout: time.Second})
		if got.OK || len(got.Phases) != 1 || !strings.Contains(got.Phases[0].Output, tc.msg) || first(root, "changed") != "" {
			t.Fatalf("%+v", got)
		}
	}
}

func TestVerifyEvidenceEnabledOnlyAndScope(t *testing.T) {
	root := testHome(t)
	r := recipe("fixture", "custom")
	result := Result{OK: true, Recipe: "fixture", Phases: []Phase{{Phase: "test", Command: "test", Output: "ok"}}}
	path := filepath.Join(os.Getenv("HERMES_HOME"), "verification_evidence.db")
	if err := Record(root, r, result, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("disabled ledger created %v", err)
	}
	t.Setenv("HERMES_VERIFY_ON_STOP", "1")
	t.Setenv("HERMES_SESSION_ID", "one")
	if err := Record(root, r, result, false); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	t.Setenv("HERMES_SESSION_ID", "two")
	for i, tc := range []struct {
		ok, partial   bool
		event         int
		status, scope string
	}{
		{true, true, 1, "passed", "targeted"}, {false, false, 1, "failed", "full"}, {true, false, 4, "passed", "full"},
	} {
		result.OK = tc.ok
		if err := Record(root, r, result, tc.partial); err != nil {
			t.Fatal(err)
		}
		var event int
		if err := db.QueryRow("SELECT last_event_id FROM verification_state WHERE session_id='one'").Scan(&event); err != nil || event != tc.event {
			t.Fatalf("%d %d %v", i, event, err)
		}
		var status, scope, output string
		if err := db.QueryRow("SELECT status,scope,output_summary FROM verification_events ORDER BY id DESC LIMIT 1").Scan(&status, &scope, &output); err != nil || status != tc.status || scope != tc.scope || output != "[test] test\nok" {
			t.Fatalf("%d %s %s %s %v", i, status, scope, output, err)
		}
	}
}

func TestVerifyManifestCannotEscapeOnSave(t *testing.T) {
	root := testHome(t)
	if err := os.Symlink(t.TempDir(), filepath.Join(root, ".hermes")); err != nil {
		t.Fatal(err)
	}
	if _, err := Save(root, recipe("fixture", "unknown")); err == nil {
		t.Fatal("followed manifest symlink")
	}
	r := DecodeRecipe(map[string]any{"appLabel": " test ", "startPort": " 4000 ", "installCommands": []any{" a ", 2, "b"}, "readiness_path": "http://example.invalid"})
	if r.Name != "test" || r.Port == nil || *r.Port != 4000 || r.Readiness != "/" || fmt.Sprint(r.Bootstrap) != "[a b]" {
		t.Fatal(r)
	}
}
