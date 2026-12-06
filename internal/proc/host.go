package proc

import (
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

// Host is the process-level context the official env builders read beyond the env they are
// given: os.environ lookups, the hermes install dir, container detection and the passwd home.
// DefaultHost reads the real process; tests substitute a fake (see proc_env oracle replay).
type Host struct {
	Getenv       func(string) string
	Environ      func() map[string]string
	HermesBinDir func() string
	IsContainer  func() bool
	PasswdHome   func() string
	TempDir      func() string
	// KanbanHome is hermes_cli.kanban_db.kanban_home(): HERMES_KANBAN_HOME, else the default
	// Hermes root (shared across profiles).
	KanbanHome func() string
}

// DefaultHost reads the running process.
var DefaultHost = Host{
	Getenv:       os.Getenv,
	Environ:      EnvironMap,
	HermesBinDir: hermesBinDir,
	IsContainer:  isContainer,
	PasswdHome:   passwdHome,
	TempDir:      os.TempDir,
	KanbanHome:   defaultKanbanHome,
}

// EnvironMap snapshots os.Environ() as a map (first occurrence wins, as Python's os.environ).
func EnvironMap() map[string]string {
	out := map[string]string{}
	for _, kv := range os.Environ() {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if _, dup := out[k]; !dup {
			out[k] = v
		}
	}
	return out
}

// EnvList renders an env map as KEY=VALUE pairs for exec.Cmd.Env.
func EnvList(env map[string]string) []string {
	out := make([]string, 0, len(env))
	for k, v := range env {
		out = append(out, k+"="+v)
	}
	return out
}

// hermesBinDir ports terminal_backends.local._resolve_hermes_bin_dir for a Go binary: the
// directory of `hermes` on PATH, else the running executable's directory when it is `hermes`.
func hermesBinDir() string {
	if p, err := exec.LookPath("hermes"); err == nil {
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		d := filepath.Dir(p)
		if st, err := os.Stat(d); err == nil && st.IsDir() {
			return d
		}
	}
	if exe, err := os.Executable(); err == nil {
		base := strings.ToLower(filepath.Base(exe))
		if base == "hermes" || strings.HasPrefix(base, "hermes.") {
			return filepath.Dir(exe)
		}
	}
	return ""
}

func passwdHome() string {
	u, err := user.Current()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(u.HomeDir)
}

// isContainer mirrors hermes_platform.host.runtime.is_container's file probes.
func isContainer() bool {
	for _, p := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	if b, err := os.ReadFile("/proc/1/cgroup"); err == nil {
		s := string(b)
		for _, m := range []string{"docker", "kubepods", "containerd", "lxc"} {
			if strings.Contains(s, m) {
				return true
			}
		}
	}
	return false
}

func defaultKanbanHome() string {
	if o := strings.TrimSpace(os.Getenv("HERMES_KANBAN_HOME")); o != "" {
		return expandUser(o, os.Getenv)
	}
	return home.DefaultRoot()
}

// expandUser is os.path.expanduser: a leading ~ becomes $HOME (else the passwd home).
func expandUser(p string, getenv func(string) string) string {
	if p != "~" && !strings.HasPrefix(p, "~/") {
		return p
	}
	h := getenv("HOME")
	if h == "" {
		h = passwdHome()
	}
	if h == "" {
		return p
	}
	return strings.TrimSuffix(h, "/") + p[1:]
}

// expandVars is os.path.expandvars: $NAME and ${NAME} with a set value are replaced, others kept.
func expandVars(p string, getenv func(string) string) string {
	if !strings.Contains(p, "$") {
		return p
	}
	var b strings.Builder
	for i := 0; i < len(p); {
		if p[i] != '$' || i+1 >= len(p) {
			b.WriteByte(p[i])
			i++
			continue
		}
		if p[i+1] == '{' {
			end := strings.IndexByte(p[i+2:], '}')
			if end < 0 {
				b.WriteString(p[i:])
				break
			}
			name := p[i+2 : i+2+end]
			if v, ok := lookupSet(name, getenv); ok {
				b.WriteString(v)
			} else {
				b.WriteString(p[i : i+3+end])
			}
			i += 3 + end
			continue
		}
		j := i + 1
		for j < len(p) && (p[j] == '_' || p[j] >= 'a' && p[j] <= 'z' || p[j] >= 'A' && p[j] <= 'Z' || p[j] >= '0' && p[j] <= '9') {
			j++
		}
		if j == i+1 {
			b.WriteByte('$')
			i++
			continue
		}
		if v, ok := lookupSet(p[i+1:j], getenv); ok {
			b.WriteString(v)
		} else {
			b.WriteString(p[i:j])
		}
		i = j
	}
	return b.String()
}

func lookupSet(name string, getenv func(string) string) (string, bool) {
	v := getenv(name)
	return v, v != ""
}

func expandHermesHome(p string, getenv func(string) string) string {
	return expandUser(expandVars(p, getenv), getenv)
}
