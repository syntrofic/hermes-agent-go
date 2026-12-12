package tools

import (
	"bytes"
	"encoding/json"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/redact"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

// Completed jobs are read-only, scoped to the spawning profile and
// conversation. A receipt never supplies an actionable PID or stdin handle.
type processReceipt struct {
	ID         string  `json:"id"`
	Command    string  `json:"command"`
	Cwd        string  `json:"cwd"`
	TaskID     string  `json:"task_id"`
	Owner      string  `json:"owner_task_id"`
	SessionKey string  `json:"session_key"`
	Parent     string  `json:"parent_session_id"`
	Started    float64 `json:"started_at"`
	Exit       *int    `json:"exit_code"`
	Reason     string  `json:"completion_reason"`
	Source     string  `json:"termination_source"`
	Notify     bool    `json:"notify_on_complete"`
	Output     string  `json:"output"`
	Sandbox    string  `json:"sandbox_key,omitempty"`
}

func processResultDir(home string, create bool) *os.Root {
	if home == "" {
		return nil
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return nil
	}
	defer root.Close()
	const dir = "logs/process-results"
	if create {
		if err := root.MkdirAll(dir, 0700); err != nil {
			return nil
		}
	}
	out, err := root.OpenRoot(dir)
	if err != nil {
		return nil
	}
	return out
}

var processFile = regexp.MustCompile(`^proc_\w+\.json$`)

func processResults(root *os.Root) []os.FileInfo {
	dir, err := root.Open(".")
	if err != nil {
		return nil
	}
	defer dir.Close()
	entries, _ := dir.ReadDir(-1)
	cutoff := time.Now().Add(-7 * 24 * time.Hour)
	var files []os.FileInfo
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !processFile.MatchString(entry.Name()) {
			continue
		}
		info, err := root.Lstat(entry.Name())
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if info.ModTime().Before(cutoff) {
			_ = root.Remove(info.Name())
			continue
		}
		files = append(files, info)
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].ModTime().Equal(files[j].ModTime()) {
			return files[i].Name() > files[j].Name()
		}
		return files[i].ModTime().After(files[j].ModTime())
	})
	for len(files) > 64 {
		_ = root.Remove(files[len(files)-1].Name())
		files = files[:len(files)-1]
	}
	return files
}

func (p *bgProc) saveReceipt() {
	if p.owner == "" {
		return
	}
	dir := processResultDir(p.home, true)
	if dir == nil {
		return
	}
	defer dir.Close()
	record := processReceipt{
		ID: p.ID, Command: redact.SensitiveText(p.Command, redact.Options{CodeFile: true, Force: true}),
		Cwd: p.Cwd, TaskID: p.owner, Owner: p.owner, SessionKey: p.owner, Parent: p.owner,
		Started: float64(p.started.UnixNano()) / 1e9, Exit: p.exit, Reason: p.reason, Source: p.source,
		Notify: p.notify, Output: redact.Force(string(p.output)),
	}
	tmp := "." + newProcID() + ".tmp"
	f, err := dir.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	defer dir.Remove(tmp)
	err = json.NewEncoder(f).Encode(record)
	if cerr := f.Close(); err != nil || cerr != nil {
		return
	}
	if dir.Rename(tmp, p.ID+".json") == nil {
		processResults(dir)
	}
}

func loadProcessReceipts(env Env, prefix string) map[string]*bgProc {
	result := map[string]*bgProc{}
	if env.TaskID == "" {
		return result
	}
	dir := processResultDir(env.HermesHome, false)
	if dir == nil {
		return result
	}
	defer dir.Close()
	var db *store.DB
	opened := false
	for _, file := range processResults(dir) {
		if !strings.HasPrefix(file.Name(), prefix) || file.Size() > 4<<20 {
			continue
		}
		data, err := dir.ReadFile(file.Name())
		if err != nil {
			continue
		}
		var r processReceipt
		if json.Unmarshal(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), &r) != nil || r.ID+".json" != file.Name() ||
			r.Parent == "" || r.Sandbox != "" || r.Exit == nil {
			continue
		}
		if r.Parent != env.TaskID {
			if !opened {
				db, _ = store.OpenReadOnly(store.DefaultPath(env.HermesHome))
				opened = true
				if db != nil {
					defer db.Close()
				}
			}
			if db == nil || !db.OwnsProcessResult(env.TaskID, r.Parent) {
				continue
			}
		}
		done := make(chan struct{})
		close(done)
		result[r.ID] = &bgProc{
			ID: r.ID, Command: r.Command, Cwd: r.Cwd, owner: env.TaskID,
			started: time.Unix(0, int64(r.Started*1e9)), finished: file.ModTime(), exit: r.Exit, reason: r.Reason,
			source: r.Source, notify: r.Notify, consumed: true, done: done, output: []rune(r.Output),
		}
	}
	return result
}
