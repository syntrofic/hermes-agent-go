package tools

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/redact"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

// GatewayProcesses is the live process view for the TUI. Completed receipts
// belong to process_manage and must never be treated as signal targets here.
type GatewayProcesses struct {
	jobs   []*bgProc
	owners map[string]bool
}

// GatewayProcessView accepts session keys from the gateway's own registry.
// A nil key slice means the sidecar's live registry, not every PID on disk.
func GatewayProcessView(states []*SessionState, dir string, keys []string) GatewayProcesses {
	var view GatewayProcesses
	all := map[string]*bgProc{}
	if keys != nil {
		view.owners = map[string]bool{}
		for _, key := range keys {
			if key != "" {
				view.owners[key] = true
			}
		}
		if len(view.owners) > 0 {
			if db, err := store.OpenReadOnly(store.DefaultPath(dir)); err == nil {
				for _, key := range keys {
					if key != "" {
						for _, id := range db.ResumeLineageIDs(key) {
							if id != "" {
								view.owners[id] = true
							}
						}
					}
				}
				db.Close()
			}
		}
	}
	for _, state := range states {
		if state == nil {
			continue
		}
		state.mu.Lock()
		for id, p := range state.procs {
			if p.home == "" || filepath.Clean(p.home) == filepath.Clean(dir) {
				all[id] = p
			}
		}
		state.mu.Unlock()
	}
	addRunningCheckpoints(all, dir, "", view.owners)
	for _, p := range all {
		view.jobs = append(view.jobs, p)
	}
	sort.Slice(view.jobs, func(i, j int) bool { return view.jobs[i].started.Before(view.jobs[j].started) })
	return view
}

func (v GatewayProcesses) visible(p *bgProc) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return v.owners == nil || v.owners[p.owner]
}

func (v GatewayProcesses) List(summary bool) []map[string]any {
	out := make([]map[string]any, 0, len(v.jobs))
	for _, p := range v.jobs {
		if !v.visible(p) {
			continue
		}
		p.mu.Lock()
		row := p.listEntryLocked()
		command := p.Command
		output := ""
		if !summary {
			output = string(p.output)
		}
		p.mu.Unlock()
		// Always redact before truncating, as shell.exec does on this boundary.
		cmd := []rune(redact.SensitiveText(command, redact.Options{Force: true, RedactURLCredentials: true, CodeFile: true}))
		if summary {
			row = map[string]any{"session_id": p.ID, "command": string(cmd[:min(80, len(cmd))]), "status": row["status"], "uptime": row["uptime_seconds"]}
		} else {
			row["command"] = string(cmd[:min(200, len(cmd))])
			body := []rune(redact.SensitiveText(output, redact.Options{Force: true, RedactURLCredentials: true}))
			row["output_preview"] = string(body[max(0, len(body)-200):])
			row["output_tail"] = string(body[max(0, len(body)-4000):])
		}
		out = append(out, row)
	}
	return out
}

func (v GatewayProcesses) Kill(id string) (map[string]any, bool) {
	prefix := processPrefix(id)
	if prefix == "" {
		return nil, false
	}
	var found *bgProc
	for _, p := range v.jobs {
		if !strings.HasPrefix(p.ID, prefix) {
			continue
		}
		if found != nil {
			return nil, false
		}
		found = p
	}
	if found == nil || !v.visible(found) {
		return nil, false
	}
	res := found.kill("process.kill")
	for _, key := range []string{"output", "command"} {
		if val, ok := res[key].(string); ok {
			res[key] = redact.SensitiveText(val, redact.Options{Force: true, RedactURLCredentials: true})
		}
	}
	return res, true
}

func (v GatewayProcesses) Stop() int {
	count := 0
	for _, p := range v.jobs {
		if !v.visible(p) {
			continue
		}
		p.mu.Lock()
		running := p.exit == nil
		p.mu.Unlock()
		if !running {
			continue
		}
		switch p.kill("process.stop")["status"] {
		case "killed", "already_exited":
			count++
		}
	}
	return count
}
