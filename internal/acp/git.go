package acp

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

// localGitMeta is official git_probe.branch + common_repo_root, run
// synchronously with a network-disabled environment. Commands are only
// `branch --show-current`, `rev-parse --short HEAD`, `rev-parse --show-toplevel`,
// and `rev-parse --path-format=absolute --git-common-dir` — never fetch/push/ls-remote.
func localGitMeta(cwd string) (branch, root string) {
	if cwd == "" {
		return "", ""
	}
	info, err := os.Stat(cwd)
	if err != nil || !info.IsDir() {
		return "", ""
	}
	branch = runGit(cwd, "branch", "--show-current")
	if branch == "" {
		branch = runGit(cwd, "rev-parse", "--short", "HEAD")
	}
	root = commonRepoRoot(cwd)
	return branch, root
}

func commonRepoRoot(cwd string) string {
	top := runGit(cwd, "rev-parse", "--show-toplevel")
	if top == "" {
		return ""
	}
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
	ctx, cancel := context.WithTimeout(context.Background(), gitProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", cwd}, args...)...)
	cmd.Env = isolatedGitEnv()
	cmd.Stdin = nil
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = nil
	if err := cmd.Run(); err != nil {
		return ""
	}
	return strings.TrimSpace(out.String())
}

// isolatedGitEnv follows official noninteractive_git_env + NO_LAZY_FETCH_ENV
// enough to keep a local probe from prompting, loading user hooks/fsmonitor,
// or doing a lazy fetch. It does not talk to remotes.
func isolatedGitEnv() []string {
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
