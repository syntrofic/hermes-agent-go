package kanban

import (
	"database/sql"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// SpawnFn is official spawn_fn(task, workspace) -> pid. Tests inject.
type SpawnFn func(task Task, workspace string) (pid int, err error)

// DefaultSpawnFn is the production hook; nil uses StubSpawn (sleep) when
// HERMES_KANBAN_SPAWN_STUB is set, else attempts `hermes` worker argv.
var DefaultSpawnFn SpawnFn

// StubSpawn starts a detached `sleep 86400` so claim/PID paths can be exercised
// without an LLM worker. Used when HERMES_KANBAN_SPAWN_STUB is truthy.
func StubSpawn(task Task, workspace string) (int, error) {
	cmd := exec.Command("sleep", "86400")
	cmd.Dir = workspace
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	pid := cmd.Process.Pid
	_ = cmd.Process.Release()
	return pid, nil
}

func resolveSpawnFn(fn SpawnFn) SpawnFn {
	if fn != nil {
		return fn
	}
	if DefaultSpawnFn != nil {
		return DefaultSpawnFn
	}
	if stubSpawnEnabled() {
		return StubSpawn
	}
	return hermesWorkerSpawn
}

func stubSpawnEnabled() bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv("HERMES_KANBAN_SPAWN_STUB")))
	return v == "1" || v == "true" || v == "yes"
}

func hermesWorkerSpawn(task Task, workspace string) (int, error) {
	// Prefer a hermes binary next to this process or on PATH.
	bin, err := os.Executable()
	if err != nil || bin == "" {
		bin = "hermes"
	}
	// hermes-agent-go binary is the CLI itself.
	args := []string{"kanban", "worker", task.ID}
	cmd := exec.Command(bin, args...)
	cmd.Dir = workspace
	cmd.Env = append(os.Environ(),
		"HERMES_KANBAN_TASK_ID="+task.ID,
		"HERMES_KANBAN_WORKSPACE="+workspace,
		"TERMINAL_CWD="+workspace,
	)
	if board := CurrentBoard(); board != "" {
		cmd.Env = append(cmd.Env, "HERMES_KANBAN_BOARD="+board)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	pid := cmd.Process.Pid
	_ = cmd.Process.Release()
	return pid, nil
}

// SetWorkerPID is official _set_worker_pid.
func SetWorkerPID(db *sql.DB, taskID string, pid int, runID *int64, claimLock *string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := db.Exec(`UPDATE tasks SET worker_pid = ?, worker_started_at = ? WHERE id = ?`, pid, now, taskID)
	if err != nil {
		return err
	}
	if runID != nil {
		_, _ = db.Exec(`UPDATE task_runs SET worker_pid = ? WHERE id = ?`, pid, *runID)
	}
	_ = claimLock
	return nil
}

// ResolveWorkspace is official resolve_workspace (scratch/dir/worktree).
// For worktree, also persists branch via SetBranchName when board is known.
func ResolveWorkspace(t Task) (string, error) {
	ws, _, err := ResolveWorkspaceWithBranch(t, "")
	return ws, err
}

// ResolveWorkspaceWithBranch returns path and resolved branch (worktree only).
func ResolveWorkspaceWithBranch(t Task, board string) (path, branch string, err error) {
	kind := t.WorkspaceKind
	if kind == "" {
		kind = "scratch"
	}
	if kind == "worktree" {
		return ResolveWorktreeWorkspace(t, board)
	}
	p, err := ResolveScratchWorkspace(t)
	return p, "", err
}

// tryDispatchSpawn claims, resolves workspace, and spawns. Returns true when a
// spawn slot was consumed.
func tryDispatchSpawn(db *sql.DB, taskID, assignee, lane string, res *DispatchResult, opts DispatchOnceOpts, perProfileCap *int, perProfileRunning map[string]int) bool {
	ttl := DefaultClaimTTLSeconds
	if opts.ClaimTTLSeconds != nil && *opts.ClaimTTLSeconds > 0 {
		ttl = *opts.ClaimTTLSeconds
	}
	var claimed Task
	var ok bool
	var err error
	expect := &assignee
	if lane == "review" {
		claimed, ok, err = ClaimReviewTask(db, taskID, ttl, "", expect)
	} else {
		claimed, ok, err = ClaimTaskExpect(db, taskID, ttl, "", expect)
	}
	if err != nil || !ok {
		return false
	}
	board := opts.Board
	if board == "" {
		board = CurrentBoard()
	}
	ws, branch, err := ResolveWorkspaceWithBranch(claimed, board)
	if err != nil {
		blocked, _ := RecordTaskFailure(db, claimed.ID, "workspace: "+err.Error(), RecordTaskFailureOpts{
			Outcome: "spawn_failed", FailureLimit: opts.FailureLimit, ReleaseClaim: true, EndRun: true,
		})
		if blocked {
			res.AutoBlocked = append(res.AutoBlocked, claimed.ID)
		}
		return false
	}
	_ = SetWorkspacePath(db, claimed.ID, ws)
	if claimed.WorkspaceKind == "worktree" {
		br := branch
		if br == "" {
			br = "wt/" + claimed.ID
		}
		_ = SetBranchName(db, claimed.ID, br)
	}
	if err := RefuseUnresolvedModel(claimed, ws, board); err != nil {
		infra := false
		if _, ok := err.(ProfileConfigUnavailable); ok {
			infra = true
		}
		blocked, _ := RecordTaskFailure(db, claimed.ID, err.Error(), RecordTaskFailureOpts{
			Outcome: "spawn_failed", FailureLimit: opts.FailureLimit, ReleaseClaim: true, EndRun: true, Infrastructure: infra,
		})
		if blocked {
			res.AutoBlocked = append(res.AutoBlocked, claimed.ID)
		}
		return false
	}
	fn := resolveSpawnFn(opts.Spawn)
	pid, err := fn(claimed, ws)
	if err != nil {
		blocked, _ := RecordTaskFailure(db, claimed.ID, err.Error(), RecordTaskFailureOpts{
			Outcome: "spawn_failed", FailureLimit: opts.FailureLimit, ReleaseClaim: true, EndRun: true,
		})
		if blocked {
			res.AutoBlocked = append(res.AutoBlocked, claimed.ID)
		}
		return false
	}
	if pid > 0 {
		runID := currentRunID(db, claimed.ID)
		_ = SetWorkerPID(db, claimed.ID, pid, runID, nil)
	}
	res.Spawned = append(res.Spawned, SpawnedRow{claimed.ID, assignee, ws})
	if perProfileCap != nil {
		perProfileRunning[assignee] = perProfileRunning[assignee] + 1
	}
	return true
}
