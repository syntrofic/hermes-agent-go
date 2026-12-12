package selfupdate

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// Candidate pins the exact commit observed by Check, including a peeled tag.
type Candidate struct {
	Before, After, Ref, Branch, Current string
}
type Options struct {
	Switch, KeepStash, NoBackup bool
	Snapshot                    func() error
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir, "-c", "core.hooksPath=/dev/null", "-c", "protocol.ext.allow=never"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	var buf bytes.Buffer
	cmd.Stdout = &buf
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s failed: %w", args[0], err)
	}
	return strings.TrimSpace(buf.String()), nil
}

var commitPattern = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
var stableTag = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)
var canaryTag = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+[-.]canary[-.0-9]+$`)

func (i Install) Check(ctx context.Context, branch, channel string) (Candidate, error) {
	var c Candidate
	if !i.Git {
		return c, errors.New("✗ Not a git repository — cannot check for updates.")
	}
	head, err := git(ctx, i.Root, "rev-parse", "HEAD")
	if err != nil {
		return c, err
	}
	if !commitPattern.MatchString(head) {
		return c, errors.New("invalid checkout commit")
	}
	c.Before = head
	c.Current, _ = git(ctx, i.Root, "symbolic-ref", "--quiet", "--short", "HEAD")
	release := branch == "" && (channel == "stable" || channel == "canary")
	var query []string
	if release {
		query = []string{"ls-remote", "--sort=-version:refname", "--tags", "origin", "v*"}
	} else {
		if branch == "" {
			branch = channel
			if branch == "" {
				branch = "main"
			}
		}
		if strings.HasPrefix(branch, "-") || strings.HasPrefix(branch, "@") || strings.ContainsAny(branch, "\x00\r\n") {
			return c, fmt.Errorf("invalid branch %q", branch)
		}
		if _, err := git(ctx, i.Root, "check-ref-format", "refs/heads/"+branch); err != nil {
			return c, fmt.Errorf("invalid branch %q", branch)
		}
		c.Ref = "refs/heads/" + branch
		c.Branch = branch
		query = []string{"ls-remote", "--heads", "origin", c.Ref}
	}
	raw, err := git(ctx, i.Root, query...)
	if err != nil {
		return c, err
	}
	refs := map[string]string{}
	for _, line := range strings.Split(raw, "\n") {
		sha, ref, ok := strings.Cut(line, "\t")
		if !ok || !commitPattern.MatchString(sha) {
			continue
		}
		refs[ref] = sha
		if release && c.Ref == "" {
			name := strings.TrimPrefix(strings.TrimSuffix(ref, "^{}"), "refs/tags/")
			if channel == "stable" && stableTag.MatchString(name) || channel == "canary" && canaryTag.MatchString(name) {
				c.Ref = "refs/tags/" + name
			}
		}
	}
	if c.Ref == "" {
		return c, fmt.Errorf("no published %s release found on origin", channel)
	}
	c.After = refs[c.Ref]
	if sha := refs[c.Ref+"^{}"]; sha != "" {
		c.After = sha
	}
	if c.After == "" {
		return c, fmt.Errorf("✗ Branch '%s' not found on origin.", branch)
	}
	return c, nil
}

// Prepare from the fetched Git object in isolation. Build errors leave the
// checkout, installed binary, local changes and active processes untouched.
func (i Install) stage(ctx context.Context, c Candidate, dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	cmd := exec.CommandContext(ctx, "git", "-C", i.Root, "archive", "--format=tar", c.After)
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	waited := false
	defer func() {
		if !waited {
			pipe.Close()
			_ = cmd.Wait()
		}
	}()
	r := tar.NewReader(pipe)
	for {
		h, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		p := filepath.FromSlash(h.Name)
		if !filepath.IsLocal(p) {
			return errors.New("invalid staged path")
		}
		if err = root.MkdirAll(filepath.Dir(p), 0700); err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err = root.MkdirAll(p, 0700); err != nil {
				return err
			}
		case tar.TypeReg:
			f, err := root.OpenFile(p, os.O_WRONLY|os.O_EXCL|os.O_CREATE, 0600)
			if err != nil {
				return err
			}
			_, err = io.Copy(f, r)
			if e := f.Close(); err == nil {
				err = e
			}
			if err != nil {
				return err
			}
		case tar.TypeSymlink:
			if filepath.IsAbs(h.Linkname) || !filepath.IsLocal(filepath.Join(filepath.Dir(p), h.Linkname)) {
				return fmt.Errorf("unsafe source symlink %s", p)
			}
			if err := root.Symlink(h.Linkname, p); err != nil {
				return err
			}
		case tar.TypeXGlobalHeader:
		default:
			return fmt.Errorf("unsupported archive entry %s", p)
		}
	}
	if _, err = io.Copy(io.Discard, pipe); err != nil {
		return err
	}
	waited = true
	if err := cmd.Wait(); err != nil {
		return err
	}
	mod, err := root.ReadFile("go.mod")
	if err != nil || !strings.HasPrefix(string(mod), "module github.com/syntrofic/hermes-agent-go\n") {
		return errors.New("origin does not contain the Hermes Go module")
	}
	return nil
}

func build(ctx context.Context, src, dest, sha string) error {
	cmd := exec.CommandContext(ctx, "go", "build", "-mod=readonly", "-buildvcs=false", "-ldflags", "-X github.com/syntrofic/hermes-agent-go/internal/version.Commit="+sha, "-o", dest, "./cmd/hermes")
	cmd.Dir = src
	cmd.Env = append(os.Environ(), "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("build failed: %w\n%s", err, strings.TrimSpace(string(out)))
	}
	probe, done := context.WithTimeout(ctx, 10*time.Second)
	defer done()
	check := exec.CommandContext(probe, dest, "--version")
	check.Dir = src
	check.Env = []string{"HOME=" + src, "HERMES_HOME=" + filepath.Join(src, ".hermes"), "PATH=" + os.Getenv("PATH")}
	out, err := check.Output()
	if err != nil || !bytes.HasPrefix(out, []byte("Hermes Agent v")) {
		return errors.New("updated binary failed its version check")
	}
	return nil
}

func (i Install) Apply(ctx context.Context, c Candidate, opts Options) error {
	if !i.Git || i.Packaged || !commitPattern.MatchString(c.After) || !commitPattern.MatchString(c.Before) || !strings.HasPrefix(c.Ref, "refs/") {
		return errors.New("not an updatable source checkout")
	}
	if c.Before == c.After && !opts.Switch {
		return nil
	}
	if c.Branch != "" && c.Branch != c.Current && !opts.Switch {
		return fmt.Errorf("checkout is on %q; pass --switch-branch to switch to %s", c.Current, c.Branch)
	}
	lock, err := os.OpenFile(filepath.Join(filepath.Dir(i.Binary), ".update.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.New("another update is running")
	}
	verify := func() error {
		now, err := git(ctx, i.Root, "rev-parse", "HEAD")
		if err != nil || now != c.Before {
			return errors.New("checkout changed during update")
		}
		branch, _ := git(ctx, i.Root, "symbolic-ref", "--quiet", "--short", "HEAD")
		if branch != c.Current {
			return errors.New("branch changed during update")
		}
		status, err := git(ctx, i.Root, "status", "--porcelain", "--untracked-files=all")
		if err != nil {
			return err
		}
		if status != "" && !opts.KeepStash {
			return errors.New("local changes detected; commit or stash them, or pass --keep-stash to park them")
		}
		return nil
	}
	if err := verify(); err != nil {
		return err
	}
	if _, err := git(ctx, i.Root, "fetch", "--no-tags", "origin", c.Ref); err != nil {
		return err
	}
	got, err := git(ctx, i.Root, "rev-parse", "FETCH_HEAD^{commit}")
	if err != nil || got != c.After {
		return errors.New("upstream changed after the update check; retry")
	}
	if c.Branch != "" && c.Current == c.Branch {
		if _, err := git(ctx, i.Root, "merge-base", "--is-ancestor", c.Before, c.After); err != nil {
			return errors.New("update is not a fast-forward")
		}
	}
	stage, err := os.MkdirTemp("", "hermes-update-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	tmp, err := os.MkdirTemp(filepath.Dir(i.Binary), ".update-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err = i.stage(ctx, c, stage); err != nil {
		return err
	}
	next := filepath.Join(tmp, "hermes")
	if err = build(ctx, stage, next, c.After); err != nil {
		return err
	}
	if !opts.NoBackup && opts.Snapshot != nil {
		if err = opts.Snapshot(); err != nil {
			return err
		}
	}
	if err = verify(); err != nil {
		return err
	}
	if opts.KeepStash {
		if _, err := git(ctx, i.Root, "stash", "push", "--include-untracked", "-m", "Hermes update "+c.Before[:12]); err != nil {
			return err
		}
	}
	prior := filepath.Join(tmp, "previous")
	if err := os.Link(i.Binary, prior); err != nil {
		return fmt.Errorf("cannot retain current binary: %w", err)
	}
	if !opts.NoBackup {
		backup := i.Binary + ".previous"
		if err := os.Link(prior, filepath.Join(tmp, "backup")); err != nil {
			return err
		}
		if err := os.Rename(filepath.Join(tmp, "backup"), backup); err != nil {
			return err
		}
	}
	if err := os.Rename(next, i.Binary); err != nil {
		return err
	}
	switch {
	case c.Branch == "":
		_, err = git(ctx, i.Root, "switch", "--detach", c.After)
	case c.Current == c.Branch:
		_, err = git(ctx, i.Root, "merge", "--ff-only", c.After)
	default:
		if _, e := git(ctx, i.Root, "show-ref", "--verify", "--quiet", "refs/heads/"+c.Branch); e == nil {
			existing, e := git(ctx, i.Root, "rev-parse", "refs/heads/"+c.Branch)
			if e != nil || existing != c.After {
				err = errors.New("local target branch differs from its remote; reconcile it first")
			} else {
				_, err = git(ctx, i.Root, "switch", c.Branch)
			}
		} else {
			_, err = git(ctx, i.Root, "switch", "-c", c.Branch, c.After)
		}
	}
	if err != nil {
		if undo := os.Rename(prior, i.Binary); undo != nil {
			return fmt.Errorf("update failed: %w; unable to restore previous binary: %v", err, undo)
		}
		return fmt.Errorf("checkout change failed; restored previous binary: %w", err)
	}
	return nil
}
