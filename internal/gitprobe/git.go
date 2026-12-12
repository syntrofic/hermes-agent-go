// Package gitprobe reads Git metadata for local ACP and gateway sessions.
package gitprobe

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Official tui_gateway.git_probe timeout for a single git spawn.
const gitProbeTimeout = 1500 * time.Millisecond

// LocalMeta is official git_probe.branch + common_repo_root, run
// synchronously with a network-disabled environment. Commands are only
// `branch --show-current`, `rev-parse --short HEAD`, `rev-parse --show-toplevel`,
// and `rev-parse --path-format=absolute --git-common-dir` — never fetch/push/ls-remote.
func LocalMeta(cwd string) (branch, root string) {
	if cwd == "" {
		return "", ""
	}
	info, err := os.Stat(cwd)
	if err != nil || !info.IsDir() {
		return "", ""
	}
	return Branch(cwd), Resolve(cwd).Repo
}

// Branch returns the current branch or the abbreviated commit for a detached HEAD.
func Branch(cwd string) string {
	if cwd == "" {
		return ""
	}
	if name := runGit(cwd, "branch", "--show-current"); name != "" {
		return name
	}
	return runGit(cwd, "rev-parse", "--short", "HEAD")
}

func commonRepoRoot(cwd, top string) string {
	gitdir := runGit(cwd, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if gitdir != "" {
		gitdir, _ = filepath.EvalSymlinks(gitdir)
		if filepath.Base(gitdir) == ".git" {
			return strings.ReplaceAll(filepath.Dir(gitdir), string(os.PathSeparator), "/")
		}
	}
	if resolved, err := filepath.EvalSymlinks(top); err == nil {
		top = resolved
	}
	return strings.ReplaceAll(top, string(os.PathSeparator), "/")
}

func runGit(cwd string, args ...string) string {
	if st, err := os.Stat(cwd); err != nil || !st.IsDir() {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", cwd}, args...)...)
	cmd.WaitDelay = 500 * time.Millisecond
	cmd.Env = IsolatedEnv()
	cmd.Stdin = nil
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = nil
	if err := cmd.Run(); err != nil {
		return ""
	}
	return strings.TrimSpace(out.String())
}

// IsolatedEnv follows official noninteractive_git_env + NO_LAZY_FETCH_ENV
// enough to keep a local probe from prompting, loading user hooks/fsmonitor,
// or doing a lazy fetch. It does not talk to remotes.
func IsolatedEnv() []string {
	env := os.Environ()
	out := make([]string, 0, len(env)+8)
	for _, kv := range env {
		key, _, _ := strings.Cut(kv, "=")
		switch {
		case key == "GIT_DIR", key == "GIT_WORK_TREE", key == "GIT_COMMON_DIR",
			key == "GIT_INDEX_FILE", key == "GIT_OBJECT_DIRECTORY",
			key == "GIT_ALTERNATE_OBJECT_DIRECTORIES", key == "GIT_NAMESPACE",
			key == "GIT_CONFIG_PARAMETERS", key == "GIT_CONFIG_COUNT",
			strings.HasPrefix(key, "GIT_CONFIG_KEY_"), strings.HasPrefix(key, "GIT_CONFIG_VALUE_"):
			continue
		default:
			out = append(out, kv)
		}
	}
	out = append(out,
		"GIT_TERMINAL_PROMPT=0",
		"GCM_INTERACTIVE=Never",
		"GIT_NO_LAZY_FETCH=1",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_CONFIG_SYSTEM="+os.DevNull,
	)
	return out
}
