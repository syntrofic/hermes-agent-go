package kanban

import (
	"database/sql"
	"fmt"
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

// ResolveWorkspace is official resolve_workspace for scratch/dir (worktree later).
func ResolveWorkspace(t Task) (string, error) {
	kind := t.WorkspaceKind
	if kind == "" {
		kind = "scratch"
	}
	if kind == "worktree" {
		return "", fmt.Errorf("worktree workspace resolution not implemented yet in hermes-agent-go")
	}
	return ResolveScratchWorkspace(t)
}

// recordSpawnFailure ends the run, releases the claim, and optionally auto-blocks.
// Returns true when the task was auto-blocked.
func recordSpawnFailure(db *sql.DB, taskID, errMsg string, infrastructure bool) (bool, error) {
	tx, err := db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	meta := map[string]any{}
	if infrastructure {
		meta["infrastructure"] = true
	}
	runID, err := endRun(tx, taskID, "spawn_failed", "spawn_failed", nil, meta, &errMsg)
	if err != nil {
		return false, err
	}
	_, err = tx.Exec(`UPDATE tasks SET status = 'ready', claim_lock = NULL, claim_expires = NULL,
		worker_pid = NULL, worker_started_at = NULL, current_run_id = NULL,
		last_failure_error = ? WHERE id = ?`, errMsg, taskID)
	if err != nil {
		return false, err
	}
	if err := AppendEvent(tx, taskID, "spawn_failed", map[string]any{
		"error": errMsg, "infrastructure": infrastructure, "run_id": runID,
	}, runID); err != nil {
		return false, err
	}
	if !infrastructure {
		_, _ = tx.Exec(`UPDATE tasks SET consecutive_failures = COALESCE(consecutive_failures, 0) + 1 WHERE id = ?`, taskID)
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return false, nil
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
	ws, err := ResolveWorkspace(claimed)
	if err != nil {
		blocked, _ := recordSpawnFailure(db, claimed.ID, "workspace: "+err.Error(), false)
		if blocked {
			res.AutoBlocked = append(res.AutoBlocked, claimed.ID)
		}
		return false
	}
	_ = SetWorkspacePath(db, claimed.ID, ws)
	fn := resolveSpawnFn(opts.Spawn)
	pid, err := fn(claimed, ws)
	if err != nil {
		blocked, _ := recordSpawnFailure(db, claimed.ID, err.Error(), false)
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
