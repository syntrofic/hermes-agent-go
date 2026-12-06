package plugins

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// IdleTasksDataRoot is $home/plugin-data.
func IdleTasksDataRoot(home string) string {
	return filepath.Join(home, "plugin-data")
}

func idleBaseState(pluginID, name string) map[string]any {
	return map[string]any{
		"plugin":                     pluginID,
		"task":                       name,
		"last_run_at":                nil,
		"run_count":                  0,
		"paused":                     false,
		"last_summary":               nil,
		"last_status":                nil,
		"last_error":                 nil,
		"last_run_duration_seconds":  nil,
		"interval_hours":             nil,
	}
}

// LoadIdleState is official load_state.
func LoadIdleState(path, pluginID, name string) map[string]any {
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}
	state := idleBaseState(pluginID, name)
	b, err := os.ReadFile(path)
	if err != nil {
		return state
	}
	var data map[string]any
	if err := json.Unmarshal(b, &data); err != nil || data == nil {
		return state
	}
	for k := range state {
		if v, ok := data[k]; ok {
			state[k] = v
		}
	}
	return state
}

// SaveIdleState is official save_state (indent=2, sort_keys=True).
func SaveIdleState(path string, state map[string]any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".idle-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	_ = os.Chmod(path, 0o644)
	return nil
}

// IdleStateEntry is one (path, state) from iter_state_files.
type IdleStateEntry struct {
	Path  string
	State map[string]any
}

// IterIdleStateFiles is official iter_state_files.
func IterIdleStateFiles(home, pluginID string) []IdleStateEntry {
	root := IdleTasksDataRoot(home)
	pattern := filepath.Join(root, "*", "idle-tasks", "*.json")
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return nil
	}
	sort.Strings(matches)
	var out []IdleStateEntry
	for _, path := range matches {
		st, err := os.Lstat(path)
		if err != nil || !st.Mode().IsRegular() || st.Mode()&os.ModeSymlink != 0 {
			continue
		}
		// plugin id from .../plugin-data/<plugin>/idle-tasks/<task>.json
		rel, err := filepath.Rel(root, path)
		if err != nil {
			continue
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		pluginGuess := ""
		if len(parts) >= 3 {
			pluginGuess = parts[0]
		}
		state := LoadIdleState(path, pluginGuess, "")
		if p, _ := state["plugin"].(string); p == "" && pluginGuess != "" {
			state["plugin"] = pluginGuess
		}
		if t, _ := state["task"].(string); t == "" {
			state["task"] = strings.TrimSuffix(filepath.Base(path), ".json")
		}
		if pluginID != "" {
			p, _ := state["plugin"].(string)
			if p != pluginID {
				continue
			}
		}
		out = append(out, IdleStateEntry{Path: path, State: state})
	}
	return out
}

// SetIdlePaused is official set_paused.
func SetIdlePaused(path string, paused bool) (map[string]any, error) {
	state := LoadIdleState(path, "", "")
	state["paused"] = paused
	if err := SaveIdleState(path, state); err != nil {
		return nil, err
	}
	return state, nil
}

// FormatIdleTasksList is the list output for cmd_idle_tasks.
func FormatIdleTasksList(entries []IdleStateEntry) string {
	if len(entries) == 0 {
		return IdleTasksNoneSeeded() + "\n"
	}
	var b strings.Builder
	for _, e := range entries {
		b.WriteString(FormatIdleTaskListLine(e.State))
		b.WriteByte('\n')
		if detail := FormatIdleTaskDetailLine(e.State); detail != "" {
			b.WriteString(detail)
			b.WriteByte('\n')
		}
	}
	return b.String()
}
