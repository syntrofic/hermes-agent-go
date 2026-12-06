package proc

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// NoDriverDiffFlags neutralize attribute-scoped diff drivers (official NO_DRIVER_DIFF_FLAGS).
func NoDriverDiffFlags() []string { return append([]string(nil), pol.NoDriverDiffFlags...) }

// NoLazyFetchEnv is official NO_LAZY_FETCH_ENV.
func NoLazyFetchEnv() map[string]string { return copyEnv(pol.NoLazyFetchEnv) }

// HardenGitArgv is _subprocess_compat.harden_git_argv: subcommand-first git args (no leading
// "git") with NoDriverDiffFlags inserted after a diff-rendering subcommand.
func HardenGitArgv(args []string) []string {
	out := append([]string{}, args...)
	for i := 0; i < len(out); {
		tok := out[i]
		if gitValueOpts.has(tok) {
			i += 2
			continue
		}
		if strings.HasPrefix(tok, "-") {
			i++
			continue
		}
		if diffRenderingSubs.has(tok) {
			res := append([]string{}, out[:i+1]...)
			res = append(res, pol.NoDriverDiffFlags...)
			return append(res, out[i+1:]...)
		}
		return out
	}
	return out
}

func isGitConfigInject(key string) bool {
	if key == "GIT_CONFIG_PARAMETERS" {
		return true
	}
	for _, p := range pol.GitConfigInjectPrefixes {
		if strings.HasPrefix(key, p) {
			return true
		}
	}
	return false
}

// NoninteractiveGitEnv is _subprocess_compat.noninteractive_git_env on DefaultHost.
func NoninteractiveGitEnv(base map[string]string) map[string]string {
	return DefaultHost.NoninteractiveGitEnv(base)
}

// NoninteractiveGitEnv: an env for internal git calls that never prompt: terminal/GCM prompts
// off, ambient GIT_CONFIG_* injection and repo-retargeting vars dropped, global/system config
// blanked, pager/editor/hooks/fsmonitor/external diff/credential helpers disabled via
// GIT_CONFIG_KEY_n, ssh in BatchMode, and the user's safe.directory list replayed in order.
func (h Host) NoninteractiveGitEnv(base map[string]string) map[string]string {
	var src map[string]string
	if base != nil {
		src = base
	} else {
		src = h.Environ()
	}
	env := copyEnv(src)
	safeDirs := userSafeDirectories(src)
	env["GIT_TERMINAL_PROMPT"] = "0"
	env["GCM_INTERACTIVE"] = "Never"
	for k := range env {
		if isGitConfigInject(k) {
			delete(env, k)
		}
	}
	delete(env, "GIT_CONFIG_COUNT")
	for _, k := range pol.GitLocationEnv {
		delete(env, k)
	}
	env["GIT_CONFIG_GLOBAL"] = os.DevNull
	env["GIT_CONFIG_SYSTEM"] = os.DevNull
	env["GIT_CONFIG_NOSYSTEM"] = "1"
	env["GIT_PAGER"] = "cat"
	env["PAGER"] = "cat"
	env["GIT_EDITOR"] = "true"
	overrides := append([][2]string{}, pol.GitConfigOverrides...)
	for i := range overrides {
		if overrides[i][0] == "core.hooksPath" {
			overrides[i][1] = os.DevNull
		}
	}
	for _, v := range safeDirs {
		overrides = append(overrides, [2]string{"safe.directory", v})
	}
	env["GIT_CONFIG_COUNT"] = strconv.Itoa(len(overrides))
	for i, kv := range overrides {
		env["GIT_CONFIG_KEY_"+strconv.Itoa(i)] = kv[0]
		env["GIT_CONFIG_VALUE_"+strconv.Itoa(i)] = kv[1]
	}
	return env
}

// userSafeDirectories is _user_safe_directories: `git config --system/--global -z --get-all
// safe.directory` under the caller's env (injection stripped), order and empty resets kept.
func userSafeDirectories(base map[string]string) []string {
	git, err := exec.LookPath("git")
	if err != nil {
		return nil
	}
	env := copyEnv(base)
	for k := range env {
		if isGitConfigInject(k) {
			delete(env, k)
		}
	}
	delete(env, "GIT_CONFIG_COUNT")
	env["GIT_TERMINAL_PROMPT"] = "0"
	var values []string
	for _, scope := range []string{"--system", "--global"} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		cmd := exec.CommandContext(ctx, git, "config", scope, "-z", "--get-all", "safe.directory")
		cmd.Env = EnvList(env)
		out, err := cmd.Output()
		cancel()
		if err != nil {
			continue
		}
		recs := strings.Split(string(out), "\x00")
		if len(recs) > 0 && recs[len(recs)-1] == "" {
			recs = recs[:len(recs)-1]
		}
		values = append(values, recs...)
	}
	return values
}

// SplitCommandLine is _subprocess_compat.split_command_line on POSIX: shlex.split.
func SplitCommandLine(line string) ([]string, error) { return ShlexSplit(line) }
