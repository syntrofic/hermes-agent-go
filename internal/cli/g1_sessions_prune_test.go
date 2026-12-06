package cli

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Goldens recorded from official v0.23.6 by scripts/oracle_sessions_prune.py.
func TestSessionsPruneArchiveMatchOfficial(t *testing.T) {
	dir := filepath.Join("..", "..", "testdata", "golden", "sessions_prune")
	raw, err := os.ReadFile(filepath.Join(dir, "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile(filepath.Join(dir, "fixture.db"))
	if err != nil {
		t.Fatal(err)
	}
	var golden struct {
		Files []string              `json:"files"`
		Cases []sessionsMutatorCase `json:"cases"`
	}
	if err := json.Unmarshal(raw, &golden); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TZ", "UTC")
	for _, tc := range golden.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HERMES_HOME", home)
			t.Setenv("HOME", home)
			os.MkdirAll(filepath.Join(home, "sessions"), 0o755)
			if err := os.WriteFile(filepath.Join(home, "state.db"), fixture, 0o644); err != nil {
				t.Fatal(err)
			}
			for _, n := range golden.Files {
				os.WriteFile(filepath.Join(home, "sessions", n), []byte("{}\n"), 0o644)
			}
			prev := runStdin
			runStdin = strings.NewReader(tc.Stdin)
			defer func() { runStdin = prev }()
			code, so, _ := run(tc.Argv...)
			if code != tc.Exit {
				t.Errorf("exit = %d, want %d", code, tc.Exit)
			}
			if so != tc.Stdout {
				t.Errorf("stdout mismatch\n got: %q\nwant: %q", so, tc.Stdout)
			}
			got := sessionsMutatorSnapshot(t, home)
			db, err := sql.Open("sqlite", filepath.Join(home, "state.db"))
			if err != nil {
				t.Fatal(err)
			}
			routing := []any{}
			rows, err := db.Query(`SELECT session_key FROM gateway_routing ORDER BY 1`)
			if err != nil {
				t.Fatal(err)
			}
			for rows.Next() {
				var s string
				rows.Scan(&s)
				routing = append(routing, s)
			}
			rows.Close()
			db.Close()
			got["routing"] = routing
			gb, _ := json.Marshal(got)
			var norm map[string]any
			json.Unmarshal(gb, &norm)
			if !reflect.DeepEqual(norm, tc.Snapshot) {
				wb, _ := json.Marshal(tc.Snapshot)
				t.Errorf("snapshot mismatch\n got: %s\nwant: %s", gb, wb)
			}
		})
	}
}
