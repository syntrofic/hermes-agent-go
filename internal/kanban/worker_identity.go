package kanban

import (
	"database/sql"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

// A board may come from an import. A recorded PID alone never authorizes
// inspection or signalling. Match the local claim, kernel process identity,
// same-user detached worker, executable, task and worker environment.
func verifiedWorker(taskID string, pid int, lock *string, started any) ([]string, bool) {
	fingerprint, ok := started.(string)
	if !ok || pid <= 1 || pid == os.Getpid() || taskID == "" || lock == nil || fingerprint == "" || fingerprint == UnverifiedWorkerFingerprint {
		return nil, false
	}
	prefix := HostPrefix()
	if prefix == "unknown:" || !strings.HasPrefix(*lock, prefix) || fingerprint != processFingerprint(pid) {
		return nil, false
	}
	if !slices.Contains(proc.PeerPIDs(), pid) {
		return nil, false
	}
	group, err := syscall.Getpgid(pid)
	if err != nil || group != pid {
		return nil, false
	}
	argv := proc.ProcessArgv(pid)
	if len(argv) != 4 || argv[1] != "kanban" || argv[2] != "worker" || argv[3] != taskID {
		return nil, false
	}
	bin, err := os.Executable()
	if err != nil {
		return nil, false
	}
	self, err := os.Stat(bin)
	if err != nil {
		return nil, false
	}
	other, err := os.Stat(argv[0])
	if err != nil || !os.SameFile(self, other) {
		return nil, false
	}
	if proc.ProcessEnv(pid, "HERMES_KANBAN_TASK_ID") != taskID || proc.ProcessEnv(pid, "HERMES_KANBAN_CLAIM_LOCK") != *lock {
		return nil, false
	}
	return argv, fingerprint == processFingerprint(pid)
}

func terminateReclaimedWorker(taskID string, pid sql.NullInt64, claimLock *string, started any) map[string]any {
	info := map[string]any{"prev_pid": nil, "host_local": false, "termination_attempted": false, "terminated": false, "sigkill": false}
	if !pid.Valid || pid.Int64 <= 1 {
		return info
	}
	p := int(pid.Int64)
	info["prev_pid"] = p
	if _, ok := verifiedWorker(taskID, p, claimLock, started); !ok {
		return info
	}
	info["host_local"] = true
	worker, err := os.FindProcess(p)
	if err != nil {
		return info
	}
	defer worker.Release()
	if _, ok := verifiedWorker(taskID, p, claimLock, started); !ok {
		return info
	}
	info["termination_attempted"] = true
	if err := worker.Signal(syscall.SIGTERM); err != nil {
		return info
	}
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); {
		if !workerAlive(pid.Int64, started) || proc.IsZombie(p) {
			info["terminated"] = true
			return info
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, ok := verifiedWorker(taskID, p, claimLock, started); ok {
		if err := worker.Kill(); err == nil {
			info["sigkill"] = true
			info["terminated"] = true
		}
	}
	return info
}

func DashboardInspectRun(db *sql.DB, run DashboardRow) DashboardRow {
	id, _ := run["id"].(int64)
	value := DashboardRow{"run_id": id, "alive": false}
	if run["ended_at"] != nil {
		value["reason"] = "run already ended"
		return value
	}
	pid, ok := run["worker_pid"].(int64)
	if !ok {
		value["reason"] = "no worker_pid recorded"
		return value
	}
	value["pid"] = pid
	var fingerprint any
	if err := db.QueryRow(`SELECT r.worker_started_at FROM task_runs r JOIN tasks t ON t.id=r.task_id
  WHERE r.id=? AND t.current_run_id=r.id AND r.worker_pid=t.worker_pid AND t.claim_lock=r.claim_lock AND r.ended_at IS NULL`, id).Scan(&fingerprint); err != nil {
		value["reason"] = "process not found"
		return value
	}
	task, _ := run["task_id"].(string)
	lock, _ := run["claim_lock"].(string)
	argv, ok := verifiedWorker(task, int(pid), &lock, fingerprint)
	if !ok {
		value["reason"] = "process not found"
		return value
	}
	return DashboardRow{"run_id": id, "alive": true, "pid": pid, "cmdline": argv, "status": "running", "cpu_percent": nil, "memory_rss_bytes": nil, "memory_vms_bytes": nil, "num_threads": nil, "num_fds": nil, "create_time": nil}
}
