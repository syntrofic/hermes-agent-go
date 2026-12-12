package kanban

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

// Prepare the receipt client, not the model executor. Only the assigned
// profile's authenticated owner is allowed to start the execution.
func receiptCommand(task Task, workspace, board, lock string, runID *int64) (*exec.Cmd, error) {
	if task.Assignee == nil || runID == nil || *runID <= 0 || lock == "" {
		return nil, fmt.Errorf("missing dispatch identity")
	}
	if os.Getenv("HERMES_TUI_GATEWAY_URL") != "" {
		return nil, fmt.Errorf("Kanban requires the assigned local profile owner")
	}
	profile, err := home.CanonValid(*task.Assignee)
	if err != nil {
		return nil, err
	}
	dir, err := home.ResolveProfileEnv(profile)
	if err != nil {
		return nil, err
	}
	claim := WorkerClaim{Board: board, TaskID: task.ID, RunID: *runID, ClaimLock: lock}
	if err := claim.CheckPath(); err != nil {
		return nil, err
	}
	if !filepath.IsAbs(workspace) {
		return nil, fmt.Errorf("worker workspace must be an absolute path")
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, "kanban", "worker", task.ID)
	cmd.Dir = workspace
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	env := proc.HermesSubprocessEnv(nil, samePath(dir, home.Dir()))
	for name := range env {
		if strings.HasPrefix(name, "HERMES_SESSION_") || strings.HasPrefix(name, "HERMES_KANBAN_") || strings.HasPrefix(name, "HERMES_TUI") || name == "HERMES_DELEGATED_CHILD_CONTEXT" || name == "HERMES_TENANT" {
			delete(env, name)
		}
	}
	env["HERMES_HOME"] = dir
	env["HERMES_PROFILE"] = profile
	env["HERMES_PROFILE_NAME"] = profile
	env["HERMES_SESSION_SOURCE"] = "kanban"
	env["HERMES_KANBAN_TASK"] = task.ID
	env["HERMES_KANBAN_TASK_ID"] = task.ID
	env["HERMES_KANBAN_BOARD"] = board
	env["HERMES_KANBAN_HOME"] = Home()
	env["HERMES_KANBAN_DB"] = claim.DB
	env["HERMES_KANBAN_WORKSPACE"] = workspace
	env["HERMES_KANBAN_WORKSPACES_ROOT"] = WorkspacesRoot(board)
	env["HERMES_KANBAN_CLAIM_LOCK"] = lock
	env["HERMES_KANBAN_RUN_ID"] = strconv.FormatInt(*runID, 10)
	env["TERMINAL_CWD"] = workspace
	if task.Tenant != nil {
		env["HERMES_TENANT"] = *task.Tenant
	}
	if task.BranchName != nil {
		env["HERMES_KANBAN_BRANCH"] = *task.BranchName
	}
	cmd.Env = proc.EnvList(env)
	return cmd, nil
}

func launchReceiptClient(task Task, workspace, board, lock string, runID *int64) (int, error) {
	cmd, err := receiptCommand(task, workspace, board, lock, runID)
	if err != nil {
		return 0, err
	}
	path := WorkerLogsDir(board)
	if err := os.MkdirAll(path, 0700); err != nil {
		return 0, err
	}
	if info, err := os.Lstat(path); err != nil || !info.IsDir() {
		return 0, fmt.Errorf("worker log directory unavailable")
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	name := task.ID + ".log"
	if info, e := root.Lstat(name); e == nil {
		if !info.Mode().IsRegular() {
			return 0, fmt.Errorf("worker log is not a regular file")
		}
		if info.Size() >= 2<<20 {
			if err := root.Rename(name, name+".1"); err != nil {
				return 0, err
			}
		}
	} else if !os.IsNotExist(e) {
		return 0, e
	}
	log, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_APPEND|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return 0, err
	}
	defer log.Close()
	cmd.Stdout = log
	cmd.Stderr = log
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	pid := cmd.Process.Pid
	go func() { _ = cmd.Wait() }()
	return pid, nil
}
