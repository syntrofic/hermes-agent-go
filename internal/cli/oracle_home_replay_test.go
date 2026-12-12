package cli

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"gopkg.in/yaml.v3"
	"math/rand"
	_ "modernc.org/sqlite"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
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
		Argv             []string          `json:"argv"`
		Stdin            string            `json:"stdin"`
		Env              map[string]string `json:"env"`
		InterruptAfter   *float64          `json:"interrupt_after"`
		InterruptWaitFor string            `json:"interrupt_wait_for"`
		InterruptSQL     []string          `json:"interrupt_sql"`
		Exit             int               `json:"exit"`
		Stdout           string            `json:"stdout"`
		Stderr           string            `json:"stderr"`
		Files            map[string]any    `json:"files"`
	} `json:"steps"`
}

func oracleContent(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func oracleWatched(t *testing.T, hh, rel string) any {
	if strings.HasPrefix(rel, "tar:") {
		hits, _ := filepath.Glob(filepath.Join(hh, rel[4:]))
		if len(hits) != 1 {
			if len(hits) == 0 {
				return nil
			}
			return len(hits)
		}
		ms, err := readTarGz(hits[0])
		if err != nil {
			t.Fatal(err)
		}
		out := []any{}
		for _, m := range ms {
			name := strings.TrimSuffix(m.hdr.Name, "/")
			var content any
			if isTarFile(m.hdr) {
				content = oracleContent(m.data)
			}
			out = append(out, []any{name, string(rune(m.hdr.Typeflag)), fmt.Sprintf("0o%o", m.hdr.Mode&0o7777), m.hdr.Linkname, content})
		}
		return out
	}
	if strings.HasPrefix(rel, "tree:") {
		root := filepath.Join(hh, rel[5:])
		if !lexists(root) {
			return nil
		}
		var rows [][]any
		filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil || p == root {
				return nil
			}
			r, _ := filepath.Rel(root, p)
			li, _ := os.Lstat(p)
			switch {
			case li.Mode()&os.ModeSymlink != 0:
				l, _ := os.Readlink(p)
				rows = append(rows, []any{r, "l", nil, l})
			case li.IsDir():
				rows = append(rows, []any{r, "d", fmt.Sprintf("0o%o", li.Mode().Perm()), nil})
			default:
				b, _ := os.ReadFile(p)
				rows = append(rows, []any{r, "f", fmt.Sprintf("0o%o", li.Mode().Perm()), oracleContent(b)})
			}
			return nil
		})
		sort.Slice(rows, func(i, j int) bool { return rows[i][0].(string) < rows[j][0].(string) })
		out := []any{}
		for _, r := range rows {
			out = append(out, r)
		}
		return out
	}
	if strings.HasPrefix(rel, "jsonmask:") {
		return oracleJSONMask(hh, rel[9:])
	}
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

// tmpMasked spells the case temp dir <TMP> inside watched values, as the recorder does.
func tmpMasked(v any, tmp string) any {
	switch x := v.(type) {
	case string:
		return strings.ReplaceAll(oraclePath(x, tmp), tmp, "<TMP>")
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = tmpMasked(e, tmp)
		}
		return out
	case map[string]any:
		out := map[string]any{}
		for k, e := range x {
			out[strings.ReplaceAll(k, tmp, "<TMP>")] = tmpMasked(e, tmp)
		}
		return out
	}
	return v
}

func normJSON(v any) any {
	b, _ := json.Marshal(v)
	var out any
	json.Unmarshal(b, &out)
	return out
}

// replayOracleHomeSuite runs every recorded case against the Go CLI in a fresh home
// (HOME=<tmp>/u, HERMES_HOME=<tmp>/u/.hermes) and compares stdout, exit and watched files.
// Resolve only aliases of the per-test directory. Comparisons still include
// every relative component, byte of file content, permission and symlink.
func oraclePath(s, tmp string) string {
	if real, err := filepath.EvalSymlinks(tmp); err == nil && real != tmp {
		return strings.ReplaceAll(s, real, tmp)
	}
	return s
}

var touchPast = regexp.MustCompile(`^touch -d '([0-9]+) days ago' ([a-zA-Z0-9._/-]+)$`)
var fixtureDate = regexp.MustCompile(`\$\(date -u -d '([0-9]+) days ago' \+%Y-%m-%dT%H:%M:%S\+00:00\)`)

func runMCPDeviceMock(t *testing.T, hh, tmp string) {
	t.Helper()
	portFile := filepath.Join(tmp, "base.txt")
	cmd := exec.Command("python3", "fixtures/mcp_oauth_device_mock.py", portFile)
	cmd.Dir = hh
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "HERMES_HOME=" + hh}
	var se bytes.Buffer
	cmd.Stderr = &se
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	deferCleanup := make(chan struct{})
	go func() { cmd.Wait(); close(deferCleanup) }()
	t.Cleanup(func() { cmd.Process.Kill(); <-deferCleanup })
	deadline := time.After(10 * time.Second)
	for {
		if b, err := os.ReadFile(portFile); err == nil && strings.HasPrefix(string(b), "http://127.0.0.1:") {
			return
		}
		select {
		case <-deferCleanup:
			t.Fatalf("mock died: %s", se.String())
		case <-deadline:
			t.Fatal("MCP mock did not become ready")
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func replayOracleHomeSuite(t *testing.T, golden string) {
	t.Helper()
	replayOracleHomeSuiteWithSetup(t, golden, nil)
}

func replayOracleHomeSuiteWithSetup(t *testing.T, golden string, setup func(*testing.T, *oracleHomeCase)) {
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
			if setup != nil {
				setup(t, &tc)
			}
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
			skillAddr := "<SKILL_HTTP>"
			for _, line := range tc.Setup {
				switch line {
				case "@serve-skills":
					srv := httptest.NewServer(http.FileServer(http.Dir(filepath.Join(tmp, "serve"))))
					t.Cleanup(srv.Close)
					skillAddr = strings.TrimPrefix(srv.URL, "http://")
					continue
				case "@serve-mcp-device":
					runMCPDeviceMock(t, hh, tmp)
					continue
				}
				if fields := touchPast.FindStringSubmatch(line); fields != nil && filepath.IsLocal(fields[2]) {
					days, _ := strconv.Atoi(fields[1])
					stamp := time.Now().UTC().AddDate(0, 0, -days)
					if err := os.Chtimes(filepath.Join(hh, fields[2]), stamp, stamp); err != nil {
						t.Fatal(err)
					}
					continue
				}
				line = fixtureDate.ReplaceAllStringFunc(line, func(expr string) string {
					days, _ := strconv.Atoi(fixtureDate.FindStringSubmatch(expr)[1])
					return time.Now().UTC().AddDate(0, 0, -days).Format("2006-01-02T15:04:05+00:00")
				})
				cmd := exec.Command("sh", "-c", strings.ReplaceAll(line, "<TMP>", tmp))
				cmd.Dir = hh
				cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + h, "HERMES_HOME=" + hh, "TZ=UTC", "LANG=C.UTF-8"}
				// The Go fixtures have no external dependencies. Reuse the toolchain's
				// standard library cache across isolated HOME directories.
				for _, key := range []string{"GOCACHE", "GOMAXPROCS"} {
					if value := os.Getenv(key); value != "" {
						cmd.Env = append(cmd.Env, key+"="+value)
					}
				}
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
				argv := make([]string, len(st.Argv))
				for k, a := range st.Argv {
					argv[k] = strings.ReplaceAll(strings.ReplaceAll(a, "<TMP>", tmp), "<SKILL_HTTP>", skillAddr)
				}
				// The recorder runs each official step with cwd=<TMP> (scripts/oracle_home_cases.py);
				// cwd-sensitive commands (project-root discovery, relative output paths) need the same.
				prevWD, _ := os.Getwd()
				os.Chdir(tmp)
				t.Setenv("PWD", tmp)
				var code int
				var so, se string
				if len(st.InterruptSQL) > 0 || st.InterruptWaitFor != "" {
					code, so, se = runWithInterruptSQL(t, hh, argv, st.InterruptWaitFor, st.InterruptSQL)
				} else {
					code, so, se = run(argv...)
				}
				os.Chdir(prevWD)
				runStdin = prev
				so = strings.ReplaceAll(oraclePath(so, tmp), skillAddr, "<SKILL_HTTP>")
				so = strings.ReplaceAll(strings.ReplaceAll(so, h, "<HOME>"), tmp, "<TMP>")
				for _, pat := range tc.Scrub {
					so = regexp.MustCompile(pat).ReplaceAllString(so, "<SCRUB>")
				}
				if tc.Err {
					se = strings.ReplaceAll(strings.ReplaceAll(oraclePath(se, tmp), h, "<HOME>"), tmp, "<TMP>")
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
				if golden == "egress.json" {
					// PID width affects only this padded cell after redaction.
					paddedPID := regexp.MustCompile(`(?m)^(  Process +<SCRUB>) +$`)
					so = paddedPID.ReplaceAllString(so, "$1")
					st.Stdout = paddedPID.ReplaceAllString(st.Stdout, "$1")
				}
				if so != st.Stdout {
					t.Errorf("step %d %v stdout\n got: %q\nwant: %q", i, st.Argv, so, st.Stdout)
				}
				got := map[string]any{}
				for _, rel := range tc.Watch {
					got[rel] = oracleWatched(t, hh, rel)
				}
				if skillAddr != "<SKILL_HTTP>" {
					b, err := json.Marshal(got)
					if err != nil {
						t.Fatal(err)
					}
					if err := json.Unmarshal(bytes.ReplaceAll(b, []byte(skillAddr), []byte("<SKILL_HTTP>")), &got); err != nil {
						t.Fatal(err)
					}
				}
				if g, w := tmpMasked(normJSON(got), tmp), normJSON(st.Files); !reflect.DeepEqual(g, w) {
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
	replayOracleHomeSuite(t, checkpointPruneGolden())
}
func TestProfileReadMatchOfficial(t *testing.T) { replayOracleHomeSuite(t, "profile_read.json") }
func TestProfileInfoAliasMatchOfficial(t *testing.T) {
	replayOracleHomeSuiteWithSetup(t, "profile_info_alias.json", profilePlatformFixture)
}
func TestProfileDescribeRenameIdentityMatchOfficial(t *testing.T) {
	replayOracleHomeSuiteWithSetup(t, "profile_rename.json", profilePlatformFixture)
}
func TestProfileDeleteMatchOfficial(t *testing.T) { replayOracleHomeSuite(t, "profile_delete.json") }
func TestProfileExportImportMatchOfficial(t *testing.T) {
	replayOracleHomeSuiteWithSetup(t, "profile_archive.json", profilePlatformFixture)
}

// oracleJSONMask mirrors the "jsonmask:<relpath>|<key-regex>" watch of scripts/oracle_home_cases.py:
// the JSON document with every value under a key fully matching key-regex replaced by "<MASK>".
func oracleJSONMask(hh, spec string) any {
	path, keyre, _ := strings.Cut(spec, "|")
	p := filepath.Join(hh, path)
	st, err := os.Stat(p)
	if err != nil {
		return nil
	}
	re := regexp.MustCompile("^(?:" + keyre + ")$")
	var mask func(v any) any
	mask = func(v any) any {
		switch x := v.(type) {
		case map[string]any:
			out := map[string]any{}
			for k, e := range x {
				if re.MatchString(k) {
					out[k] = "<MASK>"
				} else {
					out[k] = mask(e)
				}
			}
			return out
		case []any:
			out := make([]any, len(x))
			for i, e := range x {
				out[i] = mask(e)
			}
			return out
		}
		return v
	}
	b, _ := os.ReadFile(p)
	var data any
	if err := json.Unmarshal(b, &data); err != nil {
		return map[string]any{"json": string(b), "mode": fmt.Sprintf("0o%o", st.Mode().Perm())}
	}
	return map[string]any{"json": mask(data), "mode": fmt.Sprintf("0o%o", st.Mode().Perm())}
}
func TestSkillsLocalStateMatchOfficial(t *testing.T) { replayOracleHomeSuite(t, "skills_local.json") }
func TestSkillsBundledOpsMatchOfficial(t *testing.T) { replayOracleHomeSuite(t, "skills_bundled.json") }
func TestSkillsUninstallMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "skills_uninstall.json")
}
func TestSkillsAuditConfigMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "skills_audit_config.json")
}

func TestProfileExportRedactMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "profile_archive_redact.json")
}
func TestSkillsCheckMatchOfficial(t *testing.T) { replayOracleHomeSuite(t, "skills_check.json") }
func TestSkillsHubOfflineMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "skills_hub_offline.json")
}
func TestSkillsHubNetMatchOfficial(t *testing.T) { replayOracleHomeSuite(t, "skills_hub_net.json") }

// concurrentBuf is a mutex-protected buffer for watching stdout while Run executes.
type concurrentBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (c *concurrentBuf) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.b.Write(p)
}

func (c *concurrentBuf) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.b.String()
}

// runWithInterruptSQL mirrors scripts/oracle_home_cases.py interrupt_wait_for + interrupt_sql:
// run the CLI concurrently, wait until stdout/stderr contains waitFor (or start immediately),
// apply SQL inserts against HERMES_HOME/kanban.db, then let HERMES_KANBAN_MAX_POLL_TICKS finish.
func runWithInterruptSQL(t *testing.T, hermesHome string, argv []string, waitFor string, sqls []string) (int, string, string) {
	t.Helper()
	var outB, errB concurrentBuf
	done := make(chan int, 1)
	go func() {
		done <- Run(argv, &outB, &errB)
	}()
	deadline := time.After(30 * time.Second)
	ready := waitFor == ""
	for !ready {
		select {
		case code := <-done:
			return code, outB.String(), errB.String()
		case <-deadline:
			t.Fatalf("timeout waiting for %q in stdout/stderr; got stdout=%q stderr=%q", waitFor, outB.String(), errB.String())
		case <-time.After(20 * time.Millisecond):
			if strings.Contains(outB.String(), waitFor) || strings.Contains(errB.String(), waitFor) {
				ready = true
			}
		}
	}
	dbPath := filepath.Join(hermesHome, "kanban.db")
	for _, q := range sqls {
		db, err := sql.Open("sqlite", dbPath)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(q); err != nil {
			db.Close()
			t.Fatalf("interrupt_sql %q: %v", q, err)
		}
		db.Close()
	}
	select {
	case code := <-done:
		return code, outB.String(), errB.String()
	case <-time.After(30 * time.Second):
		t.Fatal("timeout waiting for poll command to finish after interrupt_sql")
		return -1, outB.String(), errB.String()
	}
}

func TestSlackMatchOfficial(t *testing.T)      { replayOracleHomeSuite(t, "slack.json") }
func TestMcpTestMatchOfficial(t *testing.T)    { replayOracleHomeSuite(t, "mcp_test.json") }
func TestMcpCatalogMatchOfficial(t *testing.T) { replayOracleHomeSuite(t, "mcp_catalog.json") }
