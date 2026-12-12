package profile

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/version"
)

var (
	versionOpRE       = regexp.MustCompile(`^\s*(>=|<=|==|!=|>|<)\s*(.+?)\s*$`)
	githubShorthandRE = regexp.MustCompile(`^github\.com/[\w.-]+/[\w.-]+/?$`)
)

func parseSemver(v string) ([3]int, error) {
	v = strings.TrimSpace(v)
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	var out [3]int
	for i := 0; i < 3 && i < len(parts); i++ {
		n, err := strconv.Atoi(parts[i])
		if err != nil {
			return out, fmt.Errorf("invalid version %q", v)
		}
		out[i] = n
	}
	return out, nil
}

func cmpSemver(a, b [3]int) int {
	for i := 0; i < 3; i++ {
		if a[i] < b[i] {
			return -1
		}
		if a[i] > b[i] {
			return 1
		}
	}
	return 0
}

// CheckHermesRequires is profile_distribution.check_hermes_requires.
func CheckHermesRequires(spec, currentVersion string) error {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil
	}
	op, target := ">=", spec
	if m := versionOpRE.FindStringSubmatch(spec); m != nil {
		op, target = m[1], strings.TrimSpace(m[2])
	}
	cur, err := parseSemver(currentVersion)
	if err != nil {
		return distErrf("This distribution requires Hermes %s%s, but you have %s.", op, target, currentVersion)
	}
	tgt, err := parseSemver(target)
	if err != nil {
		return distErrf("This distribution requires Hermes %s%s, but you have %s.", op, target, currentVersion)
	}
	c := cmpSemver(cur, tgt)
	ok := false
	switch op {
	case ">=":
		ok = c >= 0
	case "<=":
		ok = c <= 0
	case "==":
		ok = c == 0
	case "!=":
		ok = c != 0
	case ">":
		ok = c > 0
	case "<":
		ok = c < 0
	}
	if !ok {
		return distErrf("This distribution requires Hermes %s%s, but you have %s.", op, target, currentVersion)
	}
	return nil
}

func looksLikeGitURL(s string) bool {
	s = strings.TrimSpace(s)
	if strings.HasSuffix(s, ".git") {
		return true
	}
	for _, p := range []string{"git@", "ssh://", "git://", "http://", "https://"} {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return githubShorthandRE.MatchString(s)
}

func resolveGitURL(source string) string {
	s := strings.TrimSpace(source)
	if githubShorthandRE.MatchString(s) {
		s = strings.TrimRight(s, "/")
		return "https://" + s + ".git"
	}
	return s
}

func stageSource(source, workdir string) (staged, provenance string, err error) {
	src := strings.TrimSpace(source)
	if looksLikeGitURL(src) {
		url := resolveGitURL(src)
		dest := filepath.Join(workdir, "clone")
		envMap := proc.NoninteractiveGitEnv(nil)
		var env []string
		for k, v := range envMap {
			env = append(env, k+"="+v)
		}
		// Inherit PATH etc.
		env = append(os.Environ(), env...)
		cmd := exec.Command("git", "clone", "--depth", "1", url, dest)
		cmd.Env = env
		out, cerr := cmd.CombinedOutput()
		if cerr != nil {
			return "", "", distErrf("git clone failed for %s: %v\n%s", url, cerr, strings.TrimSpace(string(out)))
		}
		// Strip .git so the staged tree matches a local distribution directory.
		_ = os.RemoveAll(filepath.Join(dest, ".git"))
		staged = dest
		provenance = url
		missing := fmt.Sprintf(
			"No %s in cloned repository %s. This repository is not a Hermes profile distribution.",
			ManifestFilename, url,
		)
		if st, e := os.Stat(filepath.Join(staged, ManifestFilename)); e != nil || st.IsDir() {
			return "", "", distErr(missing)
		}
		return staged, provenance, nil
	}
	pathGuess := src
	if strings.HasPrefix(pathGuess, "~") {
		home, _ := os.UserHomeDir()
		pathGuess = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(pathGuess, "~"), string(os.PathSeparator)))
	}
	st, e := os.Stat(pathGuess)
	if e == nil && st.IsDir() {
		abs, _ := filepath.Abs(pathGuess)
		staged = abs
		provenance = abs
		missing := fmt.Sprintf(
			"No %s in %s. A local-directory source must contain a distribution.yaml at its root.",
			ManifestFilename, pathGuess,
		)
		if st2, e2 := os.Stat(filepath.Join(staged, ManifestFilename)); e2 != nil || st2.IsDir() {
			return "", "", distErr(missing)
		}
		return staged, provenance, nil
	}
	return "", "", distErrf(
		"Cannot resolve distribution source: %q. Expected a git URL (e.g. github.com/user/repo) or a local directory.",
		source,
	)
}

func rejectDistributionSymlinks(staged string) error {
	return filepath.Walk(staged, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			rel, rerr := filepath.Rel(staged, path)
			if rerr != nil {
				rel = path
			}
			return distErrf("Profile distributions cannot contain symlinks: %s", rel)
		}
		return nil
	})
}

func hasCronJobs(staged string) bool {
	st, err := os.Stat(filepath.Join(staged, cronStoreRel[0], cronStoreRel[1]))
	return err == nil && st.Mode().IsRegular()
}

func currentHermesVersion() string { return version.Version }
