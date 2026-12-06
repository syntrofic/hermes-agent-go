package plugins

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

// AdoptPlugin is official cmd_adopt with a real sidecar write.
func AdoptPlugin(ctx context.Context, home, name, dir string) (string, error) {
	meta := ReadInstallMetadata(home)
	klass := ClassifyProvenance(dir, meta)
	if klass == "" {
		return "", fmt.Errorf("%s", PluginsAdoptNotClassifiableError(name))
	}
	if klass != ProvenanceSelfCloned {
		return "", fmt.Errorf("%s", PluginsAdoptNotSelfClonedError(name, klass))
	}
	origin, err := gitOriginURL(ctx, dir)
	if err != nil || origin == "" {
		return "", fmt.Errorf("%s", PluginsAdoptNoOriginError(name))
	}
	if _, _, err := ResolveGitURL(origin); err != nil {
		return "", fmt.Errorf("%s", PluginsAdoptOriginNotInstallableError(err.Error()))
	}
	key := filepath.Base(dir)
	if _, has := meta[key]; has {
		return "", fmt.Errorf("%s", PluginsAdoptAlreadyHasProvenanceError(name))
	}
	rev := gitHeadRevision(ctx, dir)
	meta[key] = map[string]any{
		"pinned":   false,
		"revision": rev,
		"source":   CanonicalSource(origin, ""),
	}
	if err := WriteInstallMetadata(home, meta); err != nil {
		return "", err
	}
	return PluginsAdoptSuccessLine(name, origin, rev), nil
}

func gitOriginURL(ctx context.Context, dir string) (string, error) {
	gitExe, err := exec.LookPath("git")
	if err != nil {
		return "", err
	}
	env := proc.EnvList(proc.NoninteractiveGitEnv(nil))
	r := proc.Run(ctx, proc.Cmd{Argv: []string{gitExe, "remote", "get-url", "origin"}, Env: env, Dir: dir, Timeout: 15 * time.Second})
	if r.ExitCode != 0 {
		return "", fmt.Errorf("no origin")
	}
	return strings.TrimSpace(string(r.Stdout)), nil
}

func gitHeadRevision(ctx context.Context, dir string) string {
	gitExe, err := exec.LookPath("git")
	if err != nil {
		return ""
	}
	env := proc.EnvList(proc.NoninteractiveGitEnv(nil))
	r := proc.Run(ctx, proc.Cmd{Argv: []string{gitExe, "rev-parse", "HEAD"}, Env: env, Dir: dir, Timeout: 15 * time.Second})
	if r.ExitCode != 0 {
		return ""
	}
	return strings.TrimSpace(string(r.Stdout))
}
