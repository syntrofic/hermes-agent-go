package tools

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
)

const processCheckpointName = "processes.json"
const processBindingEnv = "HERMES_BACKGROUND_JOB_BINDING"

// File format shared with terminal_backends/process_registry_checkpoint.py.
// Foreign (worker, remote, other profile) entries survive our read/merge/write
// unchanged. A recovered PID never supplies an input pipe or output history.
type processCheckpoint struct {
	ID        string   `json:"session_id"`
	Command   string   `json:"command"`
	PID       int      `json:"pid"`
	Scope     string   `json:"pid_scope"`
	Birth     uint64   `json:"host_start_time"`
	Cwd       string   `json:"cwd"`
	Started   float64  `json:"started_at"`
	Task      string   `json:"task_id"`
	Owner     string   `json:"owner_task_id"`
	Session   string   `json:"session_key"`
	Parent    string   `json:"parent_session_id"`
	Notify    bool     `json:"notify_on_complete"`
	Patterns  []string `json:"watch_patterns"`
	Persist   bool     `json:"persist_on_release"`
	OwnerPID  int      `json:"owner_pid"`
	OutputLog string   `json:"output_log,omitempty"`
	Sandbox   string   `json:"sandbox_key,omitempty"`
}

// A mutable checkpoint and a numeric PID alone cannot authorize a signal.
// Bind the spawned group to its profile, process ID and permitted owners.
// The parent binding allows a subagent's explicit handoff to survive a restart.
func processBinding(home, id, owner string) string {
	sum := sha256.Sum256([]byte(resolveExistingOrJoin(home) + "\x00" + id + "\x00" + owner))
	return hex.EncodeToString(sum[:])
}

func processBindingValue(home, id, owner, parent string) string {
	value := processBinding(home, id, owner)
	if parent != "" && parent != owner {
		value += "," + processBinding(home, id, parent)
	}
	return processBindingEnv + "=" + value
}

func readProcessCheckpoint(root *os.Root) ([]json.RawMessage, error) {
	f, err := root.OpenFile(processCheckpointName, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > 16<<20 {
		return nil, errors.New("invalid processes.json")
	}
	b, err := io.ReadAll(io.LimitReader(f, (16<<20)+1))
	if err != nil {
		return nil, err
	}
	var rows []json.RawMessage
	err = json.Unmarshal(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")), &rows)
	return rows, err
}

// Called under p.mu. Never replace a malformed or unrecognised checkpoint,
// and never signal any process while holding this advisory file lock.
func (p *bgProc) checkpoint(remove bool) {
	if p.owner == "" || p.home == "" || p.pid <= 1 || p.birth == 0 {
		return
	}
	root, err := os.OpenRoot(p.home)
	if err != nil {
		return
	}
	defer root.Close()
	lock, err := root.OpenFile(processCheckpointName+".lock", os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return
	}
	defer lock.Close()
	if info, err := lock.Stat(); err != nil || !info.Mode().IsRegular() {
		return
	}
	deadline := time.Now().Add(time.Second)
	for {
		err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) || time.Now().After(deadline) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	rows, err := readProcessCheckpoint(root)
	if err != nil {
		return
	}
	next := make([]json.RawMessage, 0, len(rows)+1)
	for _, raw := range rows {
		var existing processCheckpoint
		if json.Unmarshal(raw, &existing) == nil && existing.ID == p.ID && existing.PID == p.pid && existing.Birth == p.birth {
			continue
		}
		next = append(next, raw)
	}
	if !remove {
		entry := processCheckpoint{ID: p.ID, Command: redact.SensitiveText(p.Command, redact.Options{CodeFile: true, Force: true}),
			PID: p.pid, Scope: "host", Birth: p.birth, Cwd: p.Cwd, Started: float64(p.started.UnixNano()) / 1e9,
			Task: p.owner, Owner: p.owner, Session: p.owner, Parent: p.owner, Notify: p.notify,
			Patterns: append([]string{}, p.patterns...), Persist: p.persist, OwnerPID: os.Getpid()}
		raw, err := json.Marshal(entry)
		if err != nil {
			return
		}
		next = append(next, raw)
	} else if len(next) == len(rows) {
		return
	}
	tmp := "." + newProcID() + ".tmp"
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	defer root.Remove(tmp)
	err = json.NewEncoder(f).Encode(next)
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return
	}
	_ = root.Rename(tmp, processCheckpointName)
}

func (c processCheckpoint) live() bool {
	if c.PID <= 1 || c.PID == os.Getpid() || c.Birth == 0 || proc.IsZombie(c.PID) {
		return false
	}
	birth, err := proc.ProcessStartTime(c.PID)
	return err == nil && birth == c.Birth
}

func loadManagedProcesses(env Env, prefix string) map[string]*bgProc {
	all := loadProcessReceipts(env, prefix)
	if env.TaskID != "" {
		addRunningCheckpoints(all, env.HermesHome, prefix, map[string]bool{env.TaskID: true})
	}
	return all
}

func addRunningCheckpoints(all map[string]*bgProc, dir, prefix string, owners map[string]bool) {
	if len(owners) == 0 || dir == "" {
		return
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return
	}
	defer root.Close()
	rows, err := readProcessCheckpoint(root)
	if err != nil {
		return
	}
	for _, raw := range rows {
		var c processCheckpoint
		if json.Unmarshal(raw, &c) != nil || c.OutputLog != "" || c.Sandbox != "" || c.Scope != "host" ||
			!strings.HasPrefix(c.ID, prefix) || !processFile.MatchString(c.ID+".json") || all[c.ID] != nil {
			continue
		}
		if c.Owner == "" {
			c.Owner = c.Task
		}
		if !owners[c.Owner] || !c.live() {
			continue
		}
		all[c.ID] = &bgProc{ID: c.ID, Command: c.Command, Cwd: c.Cwd, pid: c.PID, birth: c.Birth, owner: c.Owner, home: dir,
			started: time.Unix(0, int64(c.Started*1e9)), notify: c.Notify, patterns: c.Patterns, persist: c.Persist,
			recovered: &c}
	}
}

func (p *bgProc) canSignalRecovered() bool {
	c := p.recovered
	if c == nil || !c.live() || c.PID == syscall.Getpgrp() {
		return false
	}
	group, err := syscall.Getpgid(c.PID)
	if err != nil || group != c.PID {
		return false
	}
	want := processBinding(p.home, p.ID, p.owner)
	binding := proc.ProcessEnv(c.PID, processBindingEnv)
	if runtime.GOOS == "darwin" && binding == "" {
		args := proc.ProcessArgv(c.PID)
		if len(args) != 3 || (args[1] != "-lic" && args[1] != "-c") {
			return false
		}
		pre, _, ok := strings.Cut(args[2], "; set +m; ")
		if !ok {
			return false
		}
		binding, ok = strings.CutPrefix(pre, ": "+processBindingEnv+"=")
		if !ok {
			return false
		}
	}
	for _, token := range strings.Split(binding, ",") {
		if token == want {
			return c.live()
		}
	}
	return false
}

func (p *bgProc) killRecovered(source string) map[string]any {
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		if !p.canSignalRecovered() {
			return map[string]any{"status": "error", "error": "Recovered process cannot be killed after restart because its original runtime handle is no longer available"}
		}
		if err := syscall.Kill(-p.pid, sig); err != nil && !errors.Is(err, syscall.ESRCH) {
			return map[string]any{"status": "error", "error": err.Error()}
		}
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			if !p.recovered.live() {
				p.checkpoint(true)
				return map[string]any{"status": "killed", "session_id": p.ID, "completion_reason": "killed", "termination_source": source, "output": ""}
			}
			time.Sleep(25 * time.Millisecond)
		}
	}
	return map[string]any{"status": "error", "session_id": p.ID, "process_running": true, "error": "Kill incomplete: session running"}
}

func (p *bgProc) waitRecovered(window time.Duration) map[string]any {
	deadline := time.Now().Add(window)
	for {
		if !p.recovered.live() {
			p.checkpoint(true)
			env := Env{HermesHome: p.home, TaskID: p.owner}
			if receipt := loadProcessReceipts(env, p.ID)[p.ID]; receipt != nil {
				return receipt.exitSnapshot("exited")
			}
			// A detached PID disappearing is not a collected exit status.
			return notFoundProcess(p.ID)
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil
		}
		if remaining > 100*time.Millisecond {
			remaining = 100 * time.Millisecond
		}
		time.Sleep(remaining)
	}
}
