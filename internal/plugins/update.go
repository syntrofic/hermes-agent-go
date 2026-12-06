package plugins

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

// UpdatePluginOptions are update_one flags (catalog re-pin consent + force).
type UpdatePluginOptions struct {
	Force       bool
	Interactive bool
	AskYes      func(prompt string) bool
	WidenLog    io.Writer
}

// UpdatePlugin is official update_one: catalog installs re-pin to the reviewed
// SHA (never git pull); other installs refuse pinned / non-git / recalled, then
// git pull (or re-clone from recorded source).
func UpdatePlugin(ctx context.Context, home, name, dir string, opts UpdatePluginOptions) (output string, moved bool, err error) {
	meta := ReadInstallMetadata(home)
	key := filepath.Base(dir)
	rec := meta[key]
	if CatalogInstallRecordForDir(home, dir) != nil {
		line, changed, err := UpdateCatalogPlugin(ctx, home, name, dir, RepinOptions{
			Interactive: opts.Interactive,
			Force:       opts.Force,
			AskYes:      opts.AskYes,
			WidenLog:    opts.WidenLog,
		})
		return line, changed, err
	}
	if b, _ := rec["pinned"].(bool); b {
		src := asString(rec["source"])
		rev := asString(rec["revision"])
		return "", false, fmt.Errorf("%s", PluginsUpdatePinnedRefuse(name, rev, src))
	}
	if msg := RefuseIfInstalledRemoved(home, name, dir); msg != "" {
		return "", false, fmt.Errorf("%s", msg)
	}
	gitMarker := filepath.Join(dir, ".git")
	if _, err := os.Lstat(gitMarker); err != nil {
		source := asString(rec["source"])
		if source == "" {
			return "", false, fmt.Errorf("%s", PluginsUpdateNotGitRefuse(name))
		}
		// Subdir / no-.git installs: re-clone from recorded source.
		res, err := InstallFromGit(ctx, home, source, InstallOptions{Force: true, Enable: boolPtr(false), AllowRemoved: boolFrom(rec["allow_removed"])})
		if err != nil {
			return "", false, err
		}
		prev := asString(rec["revision"])
		if res.Revision != "" && res.Revision == prev {
			return "Already up to date.", false, nil
		}
		return fmt.Sprintf("Re-installed from %s: %s..%s", source, shortSHA8(prev), shortSHA8(res.Revision)), true, nil
	}
	gitExe, err := exec.LookPath("git")
	if err != nil {
		return "", false, fmt.Errorf("git is not installed or not in PATH.")
	}
	env := proc.EnvList(proc.NoninteractiveGitEnv(nil))
	r := proc.Run(ctx, proc.Cmd{Argv: []string{gitExe, "pull", "--ff-only"}, Env: env, Dir: dir, Timeout: 120 * time.Second})
	out := strings.TrimSpace(string(r.Stdout) + string(r.Stderr))
	if r.ExitCode != 0 {
		return "", false, fmt.Errorf("git pull failed: %s", out)
	}
	rev := gitHeadRevision(ctx, dir)
	if rec == nil {
		rec = map[string]any{}
	}
	rec["revision"] = rev
	meta[key] = rec
	_ = WriteInstallMetadata(home, meta)
	if strings.Contains(out, "Already up to date") {
		return "Already up to date.", false, nil
	}
	return out, true, nil
}

func boolPtr(v bool) *bool { return &v }
