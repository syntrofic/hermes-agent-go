package cli

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math/rand"
	_ "modernc.org/sqlite"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"gopkg.in/yaml.v3"
)

// oracleHomeCase is one case recorded by scripts/oracle_home_cases.py from official v0.23.6.
type oracleHomeCase struct {
	Name  string              `json:"name"`
	Files map[string]string   `json:"files"`
	SQL   map[string][]string `json:"sql"`
	Scrub []string            `json:"scrub"`
	Setup []string            `json:"setup"`
	Copy  map[string]string   `json:"copy"`
	Err   bool                `json:"stderr"`
	Watch []string            `json:"watch"`
	Steps []struct {
		Argv   []string          `json:"argv"`
		Stdin  string            `json:"stdin"`
		Env    map[string]string `json:"env"`
		Exit   int               `json:"exit"`
		Stdout string            `json:"stdout"`
		Stderr string            `json:"stderr"`
		Files  map[string]any    `json:"files"`
	} `json:"steps"`
}

func oracleWatched(t *testing.T, hh, rel string) any {
	if strings.HasPrefix(rel, "sql:") {
		path, query, _ := strings.Cut(rel[4:], "|")
		if _, err := os.Stat(filepath.Join(hh, path)); err != nil {
			return nil
		}
		db, err := sql.Open("sqlite", filepath.Join(hh, path))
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
		names := []any{}
		var ss []string
		for _, e := range ents {
			ss = append(ss, e.Name())
		}
		sort.Strings(ss)
		for _, s := range ss {
			names = append(names, s)
		}
		return names
	}
	b, _ := os.ReadFile(p)
	mode := fmt.Sprintf("0o%o", st.Mode().Perm())
	if strings.HasSuffix(rel, ".yaml") || strings.HasSuffix(rel, ".yml") {
		var v any
		if err := yaml.Unmarshal(b, &v); err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		return map[string]any{"yaml": v, "raw": string(b), "mode": mode}
	}
	return map[string]any{"text": string(b), "mode": mode}
}

func normJSON(v any) any {
	b, _ := json.Marshal(v)
	var out any
	json.Unmarshal(b, &out)
	return out
}

// replayOracleHomeSuite runs every recorded case against the Go CLI in a fresh home
// (HOME=<tmp>/u, HERMES_HOME=<tmp>/u/.hermes) and compares stdout, exit and watched files.
func replayOracleHomeSuite(t *testing.T, golden string) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "golden", "oracle", golden))
	if err != nil {
		t.Fatal(err)
	}
	var cases []oracleHomeCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	_ = pyval.NewMap
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			tmp := pyTempDir(t)
			h := filepath.Join(tmp, "u")
			hh := filepath.Join(h, ".hermes")
			os.MkdirAll(hh, 0o755)
			t.Setenv("HOME", h)
			t.Setenv("HERMES_HOME", hh)
			t.Setenv("TZ", "UTC")
			t.Setenv("NO_COLOR", "1")
			t.Setenv("COLUMNS", "100")
			for rel, text := range tc.Files {
				p := filepath.Join(hh, rel)
				os.MkdirAll(filepath.Dir(p), 0o755)
				os.WriteFile(p, []byte(text), 0o644)
			}
			for rel, src := range tc.Copy {
				b, err := os.ReadFile(filepath.Join("..", "..", src))
				if err != nil {
					t.Fatal(err)
				}
				p := filepath.Join(hh, rel)
				os.MkdirAll(filepath.Dir(p), 0o755)
				os.WriteFile(p, b, 0o644)
			}
			for rel, stmts := range tc.SQL {
				p := filepath.Join(hh, rel)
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
			for _, line := range tc.Setup {
				cmd := exec.Command("sh", "-c", line)
				cmd.Dir = hh
				cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + h, "HERMES_HOME=" + hh, "TZ=UTC", "LANG=C.UTF-8"}
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("setup %q: %v\n%s", line, err, out)
				}
			}
			for i, st := range tc.Steps {
				os.Setenv("HERMES_HOME", hh) // each official step is a fresh process
				for k, v := range st.Env {
					t.Setenv(k, v)
				}
				prev := runStdin
				runStdin = strings.NewReader(st.Stdin)
				code, so, se := run(st.Argv...)
				runStdin = prev
				so = strings.ReplaceAll(so, h, "<HOME>")
				for _, pat := range tc.Scrub {
					so = regexp.MustCompile(pat).ReplaceAllString(so, "<SCRUB>")
				}
				if tc.Err {
					se = strings.ReplaceAll(se, h, "<HOME>")
					for _, pat := range tc.Scrub {
						se = regexp.MustCompile(pat).ReplaceAllString(se, "<SCRUB>")
					}
					if se != st.Stderr {
						t.Errorf("step %d %v stderr\n got: %q\nwant: %q", i, st.Argv, se, st.Stderr)
					}
				}
				if code != st.Exit {
					t.Errorf("step %d %v: exit %d, want %d (stderr %q)", i, st.Argv, code, st.Exit, se)
				}
				if so != st.Stdout {
					t.Errorf("step %d %v stdout\n got: %q\nwant: %q", i, st.Argv, so, st.Stdout)
				}
				got := map[string]any{}
				for _, rel := range tc.Watch {
					got[rel] = oracleWatched(t, hh, rel)
				}
				if g, w := normJSON(got), normJSON(st.Files); !reflect.DeepEqual(g, w) {
					t.Errorf("step %d %v files\n got: %v\nwant: %v", i, st.Argv, g, w)
				}
			}
		})
	}
}

func TestMemoryOffResetMatchOfficial(t *testing.T)         { replayOracleHomeSuite(t, "memory.json") }
func TestFallbackMatchOfficial(t *testing.T)               { replayOracleHomeSuite(t, "fallback.json") }
func TestMoaMatchOfficial(t *testing.T)                    { replayOracleHomeSuite(t, "moa.json") }
func TestSkinMatchOfficial(t *testing.T)                   { replayOracleHomeSuite(t, "skin.json") }
func TestConfigSetUnsetWritesMatchOfficial(t *testing.T)   { replayOracleHomeSuite(t, "config_set.json") }
func TestToolsListEnableDisableMatchOfficial(t *testing.T) { replayOracleHomeSuite(t, "tools.json") }
func TestMemoryStatusMatchOfficial(t *testing.T)           { replayOracleHomeSuite(t, "memory_status.json") }
func TestBundlesMatchOfficial(t *testing.T)                { replayOracleHomeSuite(t, "bundles.json") }

// pyTempDir mirrors tempfile.TemporaryDirectory()'s "/tmp/tmpXXXXXXXX" so path lengths, and
// therefore Rich wrapping of printed paths, match the recorded goldens.
func pyTempDir(t *testing.T) string {
	t.Helper()
	const chars = "abcdefghijklmnopqrstuvwxyz0123456789_"
	for {
		b := make([]byte, 8)
		for i := range b {
			b[i] = chars[rand.Intn(len(chars))]
		}
		d := filepath.Join("/tmp", "tmp"+string(b))
		if err := os.Mkdir(d, 0o700); err == nil {
			t.Cleanup(func() { os.RemoveAll(d) })
			return d
		}
	}
}
func TestCronLedgerMatchOfficial(t *testing.T)  { replayOracleHomeSuite(t, "cron_ledger.json") }
func TestCheckpointsMatchOfficial(t *testing.T) { replayOracleHomeSuite(t, "checkpoints.json") }
func TestCheckpointsPruneMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "checkpoints_prune.json")
}
func TestProfileReadMatchOfficial(t *testing.T) { replayOracleHomeSuite(t, "profile_read.json") }
func TestProfileInfoAliasMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "profile_info_alias.json")
}
func TestProfileDescribeRenameIdentityMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "profile_rename.json")
}
func TestProfileDeleteMatchOfficial(t *testing.T) { replayOracleHomeSuite(t, "profile_delete.json") }
