package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/slash"
)

// oracleSlashCase is one case recorded by scripts/oracle_slash_cases.py from official
// v0.23.6 HermesCLI.process_command (lane 09, D-09-002).
type oracleSlashCase struct {
	Name  string             `json:"name"`
	Files map[string]*string `json:"files"`
	Setup []string           `json:"setup"`
	Env   map[string]string  `json:"env"`
	Watch []string           `json:"watch"`
	Steps []struct {
		Cmd    string `json:"cmd"`
		Stdout string `json:"stdout"`
		Result string `json:"result"`
	} `json:"steps"`
	Final map[string]*struct {
		Text string `json:"text"`
		Mode string `json:"mode"`
	} `json:"final"`
}

const oracleSlashBaseConfig = "model:\n  default: mock-model\n  provider: custom\n  base_url: http://127.0.0.1:9/v1\n"

// oracleSlashScrub is the suite's scrub list (kept in the suite JSON next to the case).
func oracleSlashScrubs(t *testing.T, suite, name string) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "scripts", "oracle_suites", suite+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Cases []struct {
			Name  string   `json:"name"`
			Scrub []string `json:"scrub"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	for _, c := range s.Cases {
		if c.Name == name {
			return c.Scrub
		}
	}
	return nil
}

// oracleSlashHome lays out one case's isolated HOME/HERMES_HOME/cwd and returns
// (tmp, home, hermesHome, wd). The process cwd and env are restored by t.Cleanup.
func oracleSlashHome(t *testing.T, c oracleSlashCase) (string, string, string, string) {
	t.Helper()
	tmp := t.TempDir()
	h := filepath.Join(tmp, "u")
	hh := filepath.Join(h, ".hermes")
	wd := filepath.Join(tmp, "w")
	for _, d := range []string{hh, wd} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]*string{"config.yaml": ptr(oracleSlashBaseConfig)}
	for k, v := range c.Files {
		files[k] = v
	}
	for rel, text := range files {
		if text == nil {
			continue
		}
		p := filepath.Join(hh, rel)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(*text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", h)
	t.Setenv("HERMES_HOME", hh)
	t.Setenv("TZ", "UTC")
	t.Setenv("HERMES_MANAGED_DIR", filepath.Join(tmp, "no-managed"))
	for k, v := range c.Env {
		t.Setenv(k, strings.ReplaceAll(v, "<TMP>", tmp))
	}
	for _, line := range c.Setup {
		cmd := exec.Command("sh", "-c", strings.ReplaceAll(line, "<TMP>", tmp))
		cmd.Dir = wd
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("setup %q: %v %s", line, err, out)
		}
	}
	prev, _ := os.Getwd()
	if err := os.Chdir(wd); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(prev) })
	return tmp, h, hh, wd
}

func ptr(s string) *string { return &s }

func loadOracleSlashSuite(t *testing.T, suite string) []oracleSlashCase {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "golden", "oracle", suite+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []oracleSlashCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	return cases
}

func normalizeSlashOut(s, h, tmp string, scrubs []string) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, h, "<HOME>"), tmp, "<TMP>")
	for _, pat := range scrubs {
		s = regexp.MustCompile(pat).ReplaceAllString(s, "<SCRUB>")
	}
	return s
}

// replayOracleSlashSuite replays every case twice: step by step through
// buildSlashEnv + slash.Dispatch (one Env for the case, like one REPL), and end to end
// through `hermes chat` with the steps piped on stdin (the scriptable line loop).
func replayOracleSlashSuite(t *testing.T, suite string) {
	for _, c := range loadOracleSlashSuite(t, suite) {
		c := c
		scrubs := oracleSlashScrubs(t, suite, c.Name)
		t.Run(c.Name+"/dispatch", func(t *testing.T) {
			tmp, h, hh, _ := oracleSlashHome(t, c)
			env := buildSlashEnv(&Ctx{Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}})
			for i, st := range c.Steps {
				res := slash.Dispatch(st.Cmd, env)
				got := normalizeSlashOut(res.Output, h, tmp, scrubs)
				if got != st.Stdout {
					t.Fatalf("step %d %q\n got: %q\nwant: %q", i, st.Cmd, got, st.Stdout)
				}
				result := "ok"
				if res.Exit {
					result = "exit"
				}
				if result != st.Result {
					t.Fatalf("step %d %q result %s want %s", i, st.Cmd, result, st.Result)
				}
			}
			checkOracleSlashFinal(t, c, hh, h, tmp, scrubs)
		})
		t.Run(c.Name+"/chat", func(t *testing.T) {
			tmp, h, hh, _ := oracleSlashHome(t, c)
			var in strings.Builder
			var want strings.Builder
			for _, st := range c.Steps {
				in.WriteString(st.Cmd + "\n")
				want.WriteString(st.Stdout)
			}
			prev := runStdin
			runStdin = strings.NewReader(in.String())
			defer func() { runStdin = prev }()
			var out, errb bytes.Buffer
			code := Run([]string{"chat"}, &out, &errb)
			if code != 0 {
				t.Fatalf("exit %d stderr %s", code, errb.String())
			}
			if got := normalizeSlashOut(out.String(), h, tmp, scrubs); got != want.String() {
				t.Fatalf("chat stdout\n got: %q\nwant: %q", got, want.String())
			}
			checkOracleSlashFinal(t, c, hh, h, tmp, scrubs)
		})
	}
}

func checkOracleSlashFinal(t *testing.T, c oracleSlashCase, hh, h, tmp string, scrubs []string) {
	t.Helper()
	for _, rel := range c.Watch {
		want := c.Final[rel]
		p := filepath.Join(hh, rel)
		st, err := os.Stat(p)
		if want == nil {
			if err == nil {
				t.Fatalf("%s exists, official has none", rel)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s missing: %v", rel, err)
		}
		b, _ := os.ReadFile(p)
		if got := normalizeSlashOut(string(b), h, tmp, scrubs); got != want.Text {
			t.Fatalf("%s\n got: %q\nwant: %q", rel, got, want.Text)
		}
		if got := fmt.Sprintf("0o%o", st.Mode().Perm()); got != want.Mode {
			t.Fatalf("%s mode %s want %s", rel, got, want.Mode)
		}
	}
}

func TestOracleSlashBatch1(t *testing.T) { replayOracleSlashSuite(t, "slash_batch1") }
func TestOracleSlashBatch2(t *testing.T) { replayOracleSlashSuite(t, "slash_batch2") }
func TestOracleSlashBatch3(t *testing.T) { replayOracleSlashSuite(t, "slash_batch3") }
