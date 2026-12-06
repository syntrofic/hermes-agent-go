package cli

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

// Goldens recorded from official v0.23.6 by scripts/oracle_sessions_mutators.py
// (TESTONLY fixture state.db; one fresh copy per case).
type sessionsMutatorCase struct {
	Name     string         `json:"name"`
	Argv     []string       `json:"argv"`
	Stdin    string         `json:"stdin"`
	Exit     int            `json:"exit"`
	Stdout   string         `json:"stdout"`
	Snapshot map[string]any `json:"snapshot"`
}

func sessionsMutatorSnapshot(t *testing.T, home string) map[string]any {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query(`SELECT id,title,title_source,pinned,hidden,archived,parent_session_id,message_count,
		(SELECT COUNT(*) FROM messages m WHERE m.session_id=sessions.id) AS rows FROM sessions ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var sessions []any
	cols, _ := rows.Columns()
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		rows.Scan(ptrs...)
		m := map[string]any{}
		for i, c := range cols {
			switch v := vals[i].(type) {
			case int64:
				m[c] = float64(v)
			case []byte:
				m[c] = string(v)
			default:
				m[c] = v
			}
		}
		sessions = append(sessions, m)
	}
	rows.Close()
	strs := func(q string) []any {
		r, err := db.Query(q)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		out := []any{}
		for r.Next() {
			var s string
			r.Scan(&s)
			out = append(out, s)
		}
		return out
	}
	files := []any{}
	if ents, err := os.ReadDir(filepath.Join(home, "sessions")); err == nil {
		var names []string
		for _, e := range ents {
			names = append(names, e.Name())
		}
		sort.Strings(names)
		for _, n := range names {
			files = append(files, n)
		}
	}
	return map[string]any{
		"sessions":        sessions,
		"state_meta_keys": strs(`SELECT key FROM state_meta WHERE key LIKE 'gateway.%' ORDER BY key`),
		"leases":          strs(`SELECT conversation_id FROM session_turn_leases ORDER BY 1`),
		"admissions":      strs(`SELECT admission_id FROM session_admissions ORDER BY 1`),
		"session_files":   files,
	}
}

func TestSessionsMutatorsMatchOfficial(t *testing.T) {
	dir := filepath.Join("..", "..", "testdata", "golden", "sessions_mutators")
	raw, err := os.ReadFile(filepath.Join(dir, "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile(filepath.Join(dir, "fixture.db"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []sessionsMutatorCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TZ", "UTC")
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HERMES_HOME", home)
			t.Setenv("HOME", home)
			os.MkdirAll(filepath.Join(home, "sessions"), 0o755)
			if err := os.WriteFile(filepath.Join(home, "state.db"), fixture, 0o644); err != nil {
				t.Fatal(err)
			}
			for _, n := range []string{"s_alpha_0001.jsonl", "s_gamma_0003.jsonl", "s_beta_0002.jsonl", "session_s_alpha_0001.json"} {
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
