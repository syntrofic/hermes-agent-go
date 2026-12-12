package tuigateway

// TUI oracle replay harness (lane 08, D-08-003). Replays goldens recorded by
// scripts/oracle_tui_cases.py against official v0.23.6 `python -m tui_gateway.entry`:
// each case gets an isolated HOME / HERMES_HOME / cwd, the same request lines
// (ids 1..n), and must produce the same response frames and watched files.

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/store"
	"gopkg.in/yaml.v3"
	_ "modernc.org/sqlite"
)

type oracleTUIStep struct {
	Request  map[string]any `json:"request"`
	Response any            `json:"response"`
	Events   []any          `json:"events"`
}

type oracleTUICase struct {
	SessionsSQL []string            `json:"sessions_sql"`
	Name        string              `json:"name"`
	Files       map[string]string   `json:"files"`
	SQL         map[string][]string `json:"sql"`
	Setup       []string            `json:"setup"`
	Env         map[string]string   `json:"env"`
	Scrub       []string            `json:"scrub"`
	ScrubMap    [][]string          `json:"scrub_map"`
	Events      bool                `json:"events"`
	Watch       []string            `json:"watch"`
	Steps       []oracleTUIStep     `json:"steps"`
	FilesAfter  map[string]any      `json:"files_after"`
}

// oracleTUIEnv is the per-case sandbox handed to a replay hook.
type oracleTUIEnv struct {
	Tmp, Home, HermesHome, Cwd string
}

// replayOracleTUISuite replays testdata/golden/oracle/<suite>.json. prepare (optional)
// runs after the sandbox is built and before the first request (point package
// globals such as sysfs roots at the sandbox there).
func replayOracleTUISuite(t *testing.T, suite string, prepare func(t *testing.T, env oracleTUIEnv)) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "golden", "oracle", suite+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []oracleTUICase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("empty suite")
	}
	// /bin/sh expands braces on macOS and /etc resolves via /private.
	// Replay responses from the same upstream release on that platform.
	var native []oracleTUICase
	if runtime.GOOS == "darwin" && (suite == "tui_shell" || suite == "tui_spawn_tree") {
		data, err := os.ReadFile("../../testdata/golden/oracle/tui_host_darwin.json")
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &native); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			tmp, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			env := oracleTUIEnv{Tmp: tmp, Home: filepath.Join(tmp, "u"), HermesHome: filepath.Join(tmp, "u", ".hermes"), Cwd: filepath.Join(tmp, "w")}
			for _, d := range []string{env.HermesHome, env.Cwd} {
				if err := os.MkdirAll(d, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			sub := func(s string) string { return strings.ReplaceAll(s, "<TMP>", tmp) }
			for rel, text := range tc.Files {
				p := sub(rel)
				if !filepath.IsAbs(p) { // os.path.join(hh, abs) == abs
					p = filepath.Join(env.HermesHome, p)
				}
				os.MkdirAll(filepath.Dir(p), 0o755)
				if err := os.WriteFile(p, []byte(sub(text)), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			for rel, stmts := range tc.SQL {
				p := filepath.Join(env.HermesHome, rel)
				os.MkdirAll(filepath.Dir(p), 0o755)
				db, err := sql.Open("sqlite", p)
				if err != nil {
					t.Fatal(err)
				}
				for _, q := range stmts {
					if _, err := db.Exec(q); err != nil {
						t.Fatal(err)
					}
				}
				db.Close()
			}
			t.Setenv("HOME", env.Home)
			t.Setenv("HERMES_HOME", env.HermesHome)
			t.Setenv("TZ", "UTC")
			t.Setenv("NO_COLOR", "1")
			t.Setenv("TERM", "dumb")
			for k, v := range tc.Env {
				t.Setenv(k, sub(v))
			}
			if len(tc.SessionsSQL) > 0 {
				db, err := store.Open(store.DefaultPath(env.HermesHome))
				if err != nil {
					t.Fatal(err)
				}
				for _, q := range tc.SessionsSQL {
					if _, err = db.SQL.Exec(sub(q)); err != nil {
						db.Close()
						t.Fatal(err)
					}
				}
				if err = db.Close(); err != nil {
					t.Fatal(err)
				}
			}
			for _, cmd := range tc.Setup {
				c := exec.Command("sh", "-c", sub(cmd))
				c.Dir = env.HermesHome
				if out, err := c.CombinedOutput(); err != nil {
					t.Fatalf("setup %q: %v %s", cmd, err, out)
				}
			}
			t.Chdir(env.Cwd)
			if prepare != nil {
				prepare(t, env)
			}
			scrubs := make([]*regexp.Regexp, 0, len(tc.Scrub))
			for _, s := range tc.Scrub {
				scrubs = append(scrubs, regexp.MustCompile(s))
			}
			type scrubRepl struct {
				re   *regexp.Regexp
				repl string
			}
			var scrubMaps []scrubRepl
			for _, pair := range tc.ScrubMap {
				if len(pair) != 2 {
					t.Fatalf("scrub_map entry needs [pat, repl], got %#v", pair)
				}
				scrubMaps = append(scrubMaps, scrubRepl{regexp.MustCompile(pair[0]), pair[1]})
			}
			clean := func(v any) any {
				b := marshalNoEscape(v)
				s := strings.ReplaceAll(strings.ReplaceAll(string(b), env.Home, "<HOME>"), tmp, "<TMP>")
				for _, re := range scrubs {
					s = re.ReplaceAllString(s, "<SCRUB>")
				}
				for _, sm := range scrubMaps {
					s = sm.re.ReplaceAllString(s, sm.repl)
				}
				var out any
				if err := json.Unmarshal([]byte(s), &out); err != nil {
					t.Fatalf("clean: %v in %s", err, s)
				}
				return out
			}
			conn := Conn{Epoch: "0123456789abcdef0123456789abcdef"}
			for i, st := range tc.Steps {
				var line string
				for _, platform := range native {
					for _, fixture := range platform.Steps {
						if reflect.DeepEqual(st.Request, fixture.Request) {
							resp := fixture.Response.(map[string]any)
							resp["id"] = float64(i + 1)
							st.Response = resp
						}
					}
				}
				if r, ok := st.Request["raw"].(string); ok {
					line = sub(r)
				} else {
					params := st.Request["params"]
					if params == nil {
						params = map[string]any{}
					}
					pb := marshalNoEscape(params)
					line = fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":%q,"params":%s}`, i+1, st.Request["method"], sub(string(pb)))
				}
				got := clean(conn.HandleLine(line))
				if !reflect.DeepEqual(got, st.Response) {
					gb, _ := json.Marshal(got)
					wb, _ := json.Marshal(st.Response)
					t.Fatalf("step %d %s\n got %s\nwant %s", i+1, line, gb, wb)
				}
			}
			for rel, want := range tc.FilesAfter {
				got := clean(watchTUI(t, env.HermesHome, rel))
				if !reflect.DeepEqual(got, want) {
					gb, _ := json.Marshal(got)
					wb, _ := json.Marshal(want)
					t.Fatalf("watch %s\n got %s\nwant %s", rel, gb, wb)
				}
			}
		})
	}
}

// watchTUI is oracle_tui_cases.py watched().
func watchTUI(t *testing.T, hh, rel string) any {
	if strings.HasPrefix(rel, "sql:") {
		path, query, _ := strings.Cut(rel[4:], "|")
		p := filepath.Join(hh, path)
		if _, err := os.Stat(p); err != nil {
			return nil
		}
		db, err := sql.Open("sqlite", p)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		rows, err := db.Query(query)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		cols, _ := rows.Columns()
		out := []any{}
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			rows.Scan(ptrs...)
			for i, v := range vals {
				if b, ok := v.([]byte); ok {
					vals[i] = string(b)
				}
			}
			out = append(out, vals)
		}
		return out
	}
	p := filepath.Join(hh, rel)
	st, err := os.Stat(p)
	if err != nil {
		return nil
	}
	if st.IsDir() {
		ents, _ := os.ReadDir(p)
		names := []string{}
		for _, e := range ents {
			names = append(names, e.Name())
		}
		sort.Strings(names)
		return names
	}
	b, _ := os.ReadFile(p)
	mode := fmt.Sprintf("0o%o", st.Mode().Perm())
	if strings.HasSuffix(rel, ".yaml") || strings.HasSuffix(rel, ".yml") {
		var v any
		yaml.Unmarshal(b, &v)
		return map[string]any{"yaml": v, "raw": string(b), "mode": mode}
	}
	if strings.HasSuffix(rel, ".json") {
		var v any
		if json.Unmarshal(b, &v) == nil {
			return map[string]any{"json": v, "mode": mode}
		}
	}
	return map[string]any{"text": string(b), "mode": mode}
}

func marshalNoEscape(v any) []byte {
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.Encode(v)
	return []byte(strings.TrimSuffix(buf.String(), "\n"))
}
