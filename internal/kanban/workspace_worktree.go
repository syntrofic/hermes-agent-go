package kanban

import (
	"bytes"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// ResolveWorktreeWorkspace is official _resolve_worktree_workspace.
func ResolveWorktreeWorkspace(t Task, board string) (path, branch string, err error) {
	branch = ""
	if t.BranchName != nil {
		branch = strings.TrimSpace(*t.BranchName)
	}
	if branch == "" {
		branch = "wt/" + t.ID
	}
	if t.WorkspacePath == nil || strings.TrimSpace(*t.WorkspacePath) == "" {
		if board == "" {
			board = CurrentBoard()
		}
		meta := ReadMetadata(board)
		boardDefault := ""
		if meta.DefaultWorkdir != nil {
			if s, ok := meta.DefaultWorkdir.(string); ok {
				boardDefault = strings.TrimSpace(s)
			}
		}
		if boardDefault == "" {
			return "", "", fmt.Errorf(
				"task %s has workspace_kind=worktree but no workspace_path, and board %s has no default_workdir set. Set a board default workdir (a git repo) or create the task with --workspace worktree:<absolute-repo-path>.",
				t.ID, pyRepr(board),
			)
		}
		anchor := expandUser(boardDefault)
		if !filepath.IsAbs(anchor) {
			return "", "", fmt.Errorf(
				"board %s default_workdir %s is not absolute; use an absolute path to a git repo",
				pyRepr(board), pyRepr(boardDefault),
			)
		}
		repoRoot := gitToplevel(anchor)
		if repoRoot == "" {
			return "", "", fmt.Errorf(
				"task %s has workspace_kind=worktree but board %s default_workdir %s is not inside a git repo",
				t.ID, pyRepr(board), pyRepr(boardDefault),
			)
		}
		return anchoredWorktree(repoRoot, t.ID, branch)
	}

	requested := expandUser(*t.WorkspacePath)
	if !filepath.IsAbs(requested) {
		return "", "", fmt.Errorf(
			"task %s has non-absolute worktree path %s; use an absolute path",
			t.ID, pyRepr(*t.WorkspacePath),
		)
	}
	requestedResolved := absResolve(requested)

	if pathExists(requested) && isLinkedWorktreeCheckout(requested) {
		actual := gitCurrentBranch(requested)
		if actual == branch {
			return requestedResolved, actual, nil
		}
		fallbackRoot := repoRootForWorktreeTarget(filepath.Dir(requested))
		if fallbackRoot != "" {
			fallback := filepath.Join(fallbackRoot, ".worktrees", t.ID)
			if pathKey(absResolve(fallback)) != pathKey(requestedResolved) {
				if err := ensureGitWorktree(fallbackRoot, fallback, branch); err != nil {
					return "", "", err
				}
				return absResolve(fallback), branch, nil
			}
		}
		if actual == "" {
			actual = branch
		}
		return requestedResolved, actual, nil
	}

	repoRoot := gitToplevel(requested)
	if repoRoot != "" && pathKey(requestedResolved) == pathKey(repoRoot) {
		return anchoredWorktree(repoRoot, t.ID, branch)
	}
	repoRoot = repoRootForWorktreeTarget(filepath.Dir(requested))
	if repoRoot == "" {
		return "", "", fmt.Errorf(
			"task %s worktree path %s is not inside a git repo and does not point at a git repo root",
			t.ID, pyRepr(*t.WorkspacePath),
		)
	}
	if err := ensureGitWorktree(repoRoot, requested, branch); err != nil {
		return "", "", err
	}
	return requested, branch, nil
}

func anchoredWorktree(repoRoot, taskID, branchName string) (string, string, error) {
	target := filepath.Join(repoRoot, ".worktrees", taskID)
	if err := ensureGitWorktree(repoRoot, target, branchName); err != nil {
		return "", "", err
	}
	return target, branchName, nil
}

func ensureGitWorktree(repoRoot, target, branchName string) error {
	target = expandUser(target)
	repoCommon := gitCommonDir(repoRoot)
	if pathExists(target) && repoCommon != "" && pathKey(gitCommonDir(target)) == pathKey(repoCommon) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	var args []string
	if gitBranchExists(repoRoot, branchName) {
		args = []string{"worktree", "add", target, branchName}
	} else {
		args = []string{"worktree", "add", "-b", branchName, target, "HEAD"}
	}
	out, code := runGitC(repoRoot, 60*time.Second, args...)
	if code != 0 {
		stderr := strings.TrimSpace(out)
		return fmt.Errorf("git worktree add failed for %s on branch %s: %s", target, branchName, stderr)
	}
	return nil
}

func runGitC(repoRoot string, timeout time.Duration, args ...string) (string, int) {
	cmdArgs := append([]string{"-C", repoRoot}, args...)
	cmd := exec.Command("git", cmdArgs...)
	// Minimal noninteractive env (avoid hooks prompting).
	env := os.Environ()
	env = append(env,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_OPTIONAL_LOCKS=0",
		"GCM_INTERACTIVE=never",
	)
	cmd.Env = env
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	if err := cmd.Start(); err != nil {
		return err.Error(), 1
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		code := 0
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				code = ee.ExitCode()
			} else {
				code = 1
			}
		}
		return buf.String(), code
	case <-time.After(timeout):
		_ = cmd.Process.Kill()
		return "git timed out", 1
	}
}

func gitOut(path string, args ...string) string {
	cmdArgs := append([]string{"-C", path}, args...)
	cmd := exec.Command("git", cmdArgs...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func gitToplevel(path string) string {
	out := gitOut(path, "rev-parse", "--show-toplevel")
	if out == "" {
		return ""
	}
	return absResolve(expandUser(out))
}

func gitBranchExists(repoRoot, branchName string) bool {
	_, code := runGitC(repoRoot, 30*time.Second, "show-ref", "--verify", "refs/heads/"+branchName)
	return code == 0
}

func gitCommonDir(path string) string {
	out := gitOut(path, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if out == "" {
		return ""
	}
	return absResolve(expandUser(out))
}

func gitCurrentBranch(path string) string {
	return gitOut(path, "branch", "--show-current")
}

func isLinkedWorktreeCheckout(path string) bool {
	out := gitOut(path, "rev-parse", "--path-format=absolute", "--git-dir", "--git-common-dir")
	lines := strings.Split(out, "\n")
	if len(lines) != 2 {
		return false
	}
	return pathKey(absResolve(lines[0])) != pathKey(absResolve(lines[1]))
}

func nearestExistingPath(path string) string {
	current := path
	for {
		if pathExists(current) {
			return current
		}
		parent := filepath.Dir(current)
		if parent == current {
			return current
		}
		current = parent
	}
}

func repoRootForWorktreeTarget(path string) string {
	current := absResolve(nearestExistingPath(path))
	for {
		if root := gitToplevel(current); root != "" {
			return root
		}
		parent := filepath.Dir(current)
		if parent == current {
			return ""
		}
		current = parent
	}
}

func pathExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func absResolve(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved
	}
	return abs
}

func pathKey(p string) string {
	return filepath.Clean(absResolve(p))
}

// SetBranchName is official set_branch_name.
func SetBranchName(db *sql.DB, taskID, branch string) error {
	_, err := db.Exec(`UPDATE tasks SET branch_name = ? WHERE id = ?`, branch, taskID)
	return err
}
