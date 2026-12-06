package proc

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

type envCase struct {
	Name       string             `json:"name"`
	Fn         string             `json:"fn"`
	ProcessEnv map[string]*string `json:"process_env"`
	Base       map[string]string  `json:"base"`
	Kwargs     map[string]any     `json:"kwargs"`
	Files      map[string]string  `json:"files"`
	Argv       []string           `json:"argv"`
}

type envGolden struct {
	Name        string          `json:"name"`
	Want        json.RawMessage `json:"want"`
	ScratchMode *string         `json:"scratch_mode"`
}

func loadJSON(t *testing.T, path string, v any) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatal(err)
	}
}

func subTMP(m map[string]string, tmp string) map[string]string {
	if m == nil {
		return nil
	}
	out := map[string]string{}
	for k, v := range m {
		out[k] = strings.ReplaceAll(v, "<TMP>", tmp)
	}
	return out
}

func fakeHost(penv map[string]string) Host {
	getenv := func(k string) string { return penv[k] }
	return Host{
		Getenv:       getenv,
		Environ:      func() map[string]string { return copyEnv(penv) },
		HermesBinDir: func() string { return "/opt/hermes/bin" },
		IsContainer:  func() bool { return false },
		PasswdHome:   func() string { return "/home/pwuser" },
		TempDir:      func() string { return "/tmp" },
		KanbanHome: func() string {
			if o := strings.TrimSpace(penv["HERMES_KANBAN_HOME"]); o != "" {
				return o
			}
			return home.RootForEnvHome(penv["HERMES_HOME"], filepath.Join(penv["HOME"], ".hermes"))
		},
	}
}

// TestEnvBuildersMatchOfficial replays testdata/golden/oracle/proc_env.json, recorded from
// official v0.23.6 build_subprocess_env / hermes_subprocess_env / noninteractive_git_env /
// harden_git_argv by scripts/oracle_proc_env.py.
func TestEnvBuildersMatchOfficial(t *testing.T) {
	var suite struct{ Cases []envCase }
	var gold struct{ Cases []envGolden }
	loadJSON(t, "../../scripts/oracle_suites/proc_env.json", &suite)
	loadJSON(t, "../../testdata/golden/oracle/proc_env.json", &gold)
	want := map[string]envGolden{}
	for _, g := range gold.Cases {
		want[g.Name] = g
	}
	if len(suite.Cases) != len(gold.Cases) || len(suite.Cases) < 30 {
		t.Fatalf("suite %d cases, golden %d", len(suite.Cases), len(gold.Cases))
	}
	for _, c := range suite.Cases {
		t.Run(c.Name, func(t *testing.T) {
			tmp, _ := filepath.EvalSymlinks(t.TempDir())
			penv := map[string]string{"HOME": "<TMP>/u", "HERMES_HOME": "<TMP>/u/.hermes", "PATH": "/usr/bin:/bin"}
			for k, v := range c.ProcessEnv {
				if v == nil {
					delete(penv, k)
				} else {
					penv[k] = *v
				}
			}
			penv = subTMP(penv, tmp)
			if err := os.MkdirAll(filepath.Join(tmp, "u", ".hermes"), 0o755); err != nil {
				t.Fatal(err)
			}
			for rel, text := range c.Files {
				p := filepath.Join(tmp, rel)
				_ = os.MkdirAll(filepath.Dir(p), 0o755)
				if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			h := fakeHost(penv)
			base := subTMP(c.Base, tmp)
			var got any
			switch c.Fn {
			case "build":
				o := BuildOptions{}
				if v, ok := c.Kwargs["scrub_secrets"].(bool); ok && !v {
					o.NoScrub = true
				}
				if v, ok := c.Kwargs["inherit_profile_home"].(bool); ok && !v {
					o.NoProfileHome = true
				}
				if ex, ok := c.Kwargs["extra"].(map[string]any); ok {
					o.Extra = map[string]string{}
					for k, v := range ex {
						o.Extra[k] = fmt.Sprint(v)
					}
				}
				got = h.BuildSubprocessEnv(base, o)
			case "hermes":
				inherit, _ := c.Kwargs["inherit_credentials"].(bool)
				got = h.HermesSubprocessEnv(base, inherit)
			case "git_env":
				got = h.NoninteractiveGitEnv(base)
			case "harden":
				got = HardenGitArgv(c.Argv)
			default:
				t.Fatalf("fn %s", c.Fn)
			}
			b, _ := json.Marshal(got)
			gotNorm := strings.ReplaceAll(string(b), tmp, "<TMP>")
			var gv, wv any
			_ = json.Unmarshal([]byte(gotNorm), &gv)
			_ = json.Unmarshal(want[c.Name].Want, &wv)
			if !reflect.DeepEqual(gv, wv) {
				t.Fatalf("mismatch\n got  %s\n want %s", gotNorm, want[c.Name].Want)
			}
			scratch := filepath.Join(tmp, "u", ".hermes", "cache", "scratch")
			var mode *string
			if st, err := os.Stat(scratch); err == nil {
				m := fmt.Sprintf("0o%o", st.Mode().Perm())
				mode = &m
			}
			if (mode == nil) != (want[c.Name].ScratchMode == nil) || (mode != nil && *mode != *want[c.Name].ScratchMode) {
				t.Fatalf("scratch mode %v want %v", mode, want[c.Name].ScratchMode)
			}
		})
	}
}
