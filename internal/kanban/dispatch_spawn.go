package kanban

import (
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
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

func resolveSpawnFn(fn SpawnFn, board, lock string, runID *int64) SpawnFn {
	if fn != nil {
		return fn
	}
	if DefaultSpawnFn != nil {
		return DefaultSpawnFn
	}
	if stubSpawnEnabled() {
		return StubSpawn
	}
	return func(task Task, workspace string) (int, error) {
		return launchReceiptClient(task, workspace, board, lock, runID)
	}
}

func stubSpawnEnabled() bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv("HERMES_KANBAN_SPAWN_STUB")))
	return v == "1" || v == "true" || v == "yes"
}

// SetWorkerPID is official _set_worker_pid.
func SetWorkerPID(db *sql.DB, taskID string, pid int, runID *int64, claimLock *string) error {
	started := processFingerprint(pid)
	if started == "" {
		started = UnverifiedWorkerFingerprint
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if runID == nil {
		runID = currentRunID(tx, taskID)
	}
	res, err := tx.Exec(`UPDATE tasks SET worker_pid=?, worker_started_at=?
 WHERE id=? AND status='running' AND current_run_id IS ? AND worker_pid IS NULL
 AND (? IS NULL OR claim_lock=?)`, pid, started, taskID, runID, claimLock, claimLock)
	if err != nil {
		return err
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rows != 0 {
		if _, err = tx.Exec(`UPDATE task_runs SET worker_pid=?,worker_started_at=? WHERE id=?`, pid, started, runID); err != nil {
			return err
		}
	}
	if err = AppendEvent(tx, taskID, "spawned", map[string]any{"pid": pid, "started_at": started}, runID); err != nil {
		return err
	}
	return tx.Commit()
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
	if (kind == "scratch" || kind == "") && (t.WorkspacePath == nil || *t.WorkspacePath == "") && board != "" {
		path := filepath.Join(WorkspacesRoot(board), t.ID)
		t.WorkspacePath = &path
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
	lock := claimerID()
	expect := &assignee
	if lane == "review" {
		claimed, ok, err = ClaimReviewTask(db, taskID, ttl, lock, expect)
	} else {
		claimed, ok, err = ClaimTaskExpect(db, taskID, ttl, lock, expect)
	}
	if err != nil || !ok {
		return false
	}
	runID := currentRunID(db, claimed.ID)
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
	fn := resolveSpawnFn(opts.Spawn, board, lock, runID)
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
		if err := SetWorkerPID(db, claimed.ID, pid, runID, &lock); err != nil {
			return false
		}
	}
	res.Spawned = append(res.Spawned, SpawnedRow{claimed.ID, assignee, ws})
	if perProfileCap != nil {
		perProfileRunning[assignee] = perProfileRunning[assignee] + 1
	}
	return true
}
