// Package worktree implements Hermes' managed Git worktree audit, archive,
// recovery and attended cleanup. A failed probe never authorizes removal.
package worktree

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

type Repo struct {
	Root string
	Home string
	env  map[string]string
	now  func() time.Time
}

func New(repo, home string) *Repo {
	env := proc.NoninteractiveGitEnv(proc.BuildSubprocessEnv(nil, proc.BuildOptions{}))
	maps.Copy(env, proc.NoLazyFetchEnv())
	env["GIT_OPTIONAL_LOCKS"] = "0"
	env["GIT_NO_REPLACE_OBJECTS"] = "1"
	env["GIT_ALLOW_PROTOCOL"] = "https:http:file"
	r := &Repo{Root: repo, Home: home, env: env, now: time.Now}
	if repo == "" {
		if res := r.probe(".", env, nil, 5, "rev-parse", "--show-toplevel"); res.ok() {
			r.Root = res.trim()
		}
	}
	return r
}

type gitResult struct {
	stdout, stderr string
	code           int
}

func (g gitResult) ok() bool     { return g.code == 0 }
func (g gitResult) trim() string { return strings.TrimSpace(g.stdout) }
func (g gitResult) err() error {
	if g.ok() {
		return nil
	}
	if msg := strings.TrimSpace(g.stderr); msg != "" {
		return fmt.Errorf("%s", msg)
	}
	return fmt.Errorf("git exited with code %d", g.code)
}

func (r *Repo) probe(dir string, env map[string]string, stdin []byte, seconds int, args ...string) gitResult {
	argv := append([]string{"git"}, proc.HardenGitArgv(args)...)
	res := proc.Run(context.Background(), proc.Cmd{Argv: argv, Dir: dir, Env: proc.EnvList(env), Stdin: stdin, Timeout: time.Duration(seconds) * time.Second, MaxOutput: 64 << 20})
	switch {
	case res.TimedOut:
		return gitResult{code: 124, stderr: fmt.Sprintf("timeout after %ds", seconds)}
	case res.Err != nil:
		return gitResult{code: 1, stderr: res.Err.Error()}
	case res.Truncated:
		return gitResult{code: 1, stderr: "git output too large"}
	}
	return gitResult{string(res.Stdout), string(res.Stderr), res.ExitCode}
}

const discoverKeys = `^(filter\..*\.(clean|smudge|process)|include\.path|includeif\..*\.path)$`

var filterKey = regexp.MustCompile(`(?i)^filter\..+\.(clean|smudge|process)$`)

func configOverride(env map[string]string, k, v string) {
	n, _ := strconv.Atoi(env["GIT_CONFIG_COUNT"])
	env["GIT_CONFIG_KEY_"+strconv.Itoa(n)] = k
	env["GIT_CONFIG_VALUE_"+strconv.Itoa(n)] = v
	env["GIT_CONFIG_COUNT"] = strconv.Itoa(n + 1)
}

// Guard against repository-selected clean, smudge and process filters. A
// conditional include can become active when Git switches branches, so check
// dormant targets too. A truncated or unreadable discovery is not usable.
func (r *Repo) repoEnv(dir string) map[string]string {
	res := r.probe(dir, r.env, nil, 2, "config", "--includes", "--show-origin", "-z", "--get-regexp", discoverKeys)
	if res.code != 0 && res.code != 1 {
		return nil
	}
	fields := strings.Split(strings.TrimSuffix(res.stdout, "\x00"), "\x00")
	if res.stdout != "" && len(fields)%2 != 0 {
		return nil
	}
	var keys []string
	targets := map[string]bool{}
	for i := 0; i+1 < len(fields); i += 2 {
		origin := fields[i]
		key, value, _ := strings.Cut(fields[i+1], "\n")
		if !strings.HasPrefix(strings.ToLower(key), "includeif.") {
			keys = append(keys, key)
			continue
		}
		file, ok := strings.CutPrefix(origin, "file:")
		if !ok {
			return nil
		}
		if !filepath.IsAbs(file) {
			top := r.probe(dir, r.env, nil, 2, "rev-parse", "--show-toplevel")
			if !top.ok() {
				return nil
			}
			file = filepath.Join(strings.TrimRight(top.stdout, "\r\n"), file)
		}
		target := value
		if strings.HasPrefix(value, "~/") {
			target = filepath.Join(os.Getenv("HOME"), value[2:])
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(file), target)
		}
		info, err := os.Stat(target)
		if os.IsNotExist(err) || targets[target] {
			continue
		}
		if err != nil || !info.Mode().IsRegular() || len(targets) >= 16 {
			return nil
		}
		targets[target] = true
		found := r.probe(dir, r.env, nil, 2, "config", "--file", target, "--name-only", "-z", "--get-regexp", discoverKeys)
		if found.code != 0 && found.code != 1 {
			return nil
		}
		for _, entry := range strings.Split(found.stdout, "\x00") {
			if strings.HasPrefix(strings.ToLower(entry), "include") {
				return nil
			}
			keys = append(keys, entry)
		}
	}
	env := maps.Clone(r.env)
	seen := map[string]bool{}
	for _, key := range keys {
		if !filterKey.MatchString(key) || seen[key] {
			continue
		}
		if len(seen) >= 256 {
			return nil
		}
		seen[key] = true
		configOverride(env, key, "")
		configOverride(env, key[:strings.LastIndexByte(key, '.')]+".required", "false")
	}
	if len(seen) > 0 {
		configOverride(env, "diff.autoRefreshIndex", "false")
	}
	return env
}

func (r *Repo) run(dir string, extra map[string]string, stdin []byte, seconds int, args ...string) gitResult {
	env := r.repoEnv(dir)
	if env == nil {
		return gitResult{code: 1, stderr: "could not verify Git filter configuration"}
	}
	maps.Copy(env, extra)
	return r.probe(dir, env, stdin, seconds, args...)
}
func (r *Repo) git(dir string, args ...string) gitResult { return r.run(dir, nil, nil, 15, args...) }
func (r *Repo) out(dir string, args ...string) string {
	res := r.git(dir, args...)
	if !res.ok() {
		return ""
	}
	return res.trim()
}
func (r *Repo) managed() string { return filepath.Join(r.Root, ".worktrees") }
func real(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err == nil {
		return resolved
	}
	if parent := filepath.Dir(abs); parent != abs {
		return filepath.Join(real(parent), filepath.Base(abs))
	}
	return abs
}
func inside(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}
func dirExists(path string) bool { st, e := os.Stat(path); return e == nil && st.IsDir() }
func symlink(path string) bool {
	st, e := os.Lstat(path)
	return e == nil && st.Mode()&os.ModeSymlink != 0
}
func exists(path string) bool { _, err := os.Lstat(path); return !os.IsNotExist(err) }
func relPath(root, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(root, path)
}
func fields(text string) []string {
	var list []string
	for _, v := range strings.Split(text, "\n") {
		if v = strings.TrimSpace(v); v != "" {
			list = append(list, v)
		}
	}
	return list
}
func epoch(t time.Time) float64 { return float64(t.UnixNano()) / 1e9 }

// A --repo value nested inside an unrelated checkout must not turn a
// maintenance request for that directory into a prune of its parent.
func (r *Repo) ownsRoot() bool {
	top := r.out(r.Root, "rev-parse", "--show-toplevel")
	return top != "" && real(top) == real(r.Root)
}
