package tuigateway

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

// Official spawn_tree.* (methods_session.py / server.py): snapshots under
// <HERMES_HOME>/spawn-trees/<sanitized-session-id>/.

const spawnTreeIndex = "_index.jsonl"

func spawnTreesRoot() string {
	root := filepath.Join(home.Dir(), "spawn-trees")
	_ = os.MkdirAll(root, 0o777)
	return root
}

func sanitizeSessionID(sessionID string) string {
	var b strings.Builder
	for _, r := range sessionID {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "unknown"
	}
	return b.String()
}

func spawnTreeSessionDir(sessionID string) string {
	d := filepath.Join(spawnTreesRoot(), sanitizeSessionID(sessionID))
	_ = os.MkdirAll(d, 0o777)
	return d
}

func asFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case nil:
		return 0, false
	case float64:
		return x, true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case string:
		f, err := strconv.ParseFloat(x, 64)
		return f, err == nil
	}
	return 0, false
}

func appendSpawnTreeIndex(sessionDir string, entry map[string]any) {
	f, err := os.OpenFile(filepath.Join(sessionDir, spawnTreeIndex), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o666)
	if err != nil {
		return
	}
	defer f.Close()
	b, _ := json.Marshal(entry)
	f.Write(append(b, '\n'))
}

func readSpawnTreeIndex(sessionDir string) []map[string]any {
	f, err := os.Open(filepath.Join(sessionDir, spawnTreeIndex))
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []map[string]any
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var m map[string]any
		if json.Unmarshal(line, &m) == nil {
			out = append(out, m)
		}
	}
	return out
}

func legacySpawnTreeEntry(path, sessionDirName string) map[string]any {
	st, err := os.Stat(path)
	if err != nil {
		return nil
	}
	raw := map[string]any{}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &raw)
	}
	subagents, _ := raw["subagents"].([]any)
	count := 0
	if subagents != nil {
		count = len(subagents)
	}
	sid, _ := raw["session_id"].(string)
	if sid == "" {
		sid = sessionDirName
	}
	finished := raw["finished_at"]
	if finished == nil {
		finished = float64(st.ModTime().Unix()) + float64(st.ModTime().Nanosecond())/1e9
	}
	label, _ := raw["label"].(string)
	return map[string]any{
		"path": path, "session_id": sid, "finished_at": finished,
		"started_at": raw["started_at"], "label": label, "count": count,
	}
}

func finishedAtKey(e map[string]any) float64 {
	f, ok := asFloat(e["finished_at"])
	if !ok {
		return 0
	}
	return f
}

func init() {
	Register("spawn_tree.save", func(c Conn, rid any, params map[string]any) any {
		sessionID := StrParam(params, "session_id", "")
		subagents, ok := params["subagents"].([]any)
		if !ok || len(subagents) == 0 {
			return Err(rid, 4000, "subagents list required")
		}
		var started any
		if v, ok := params["started_at"]; ok && PyTruthy(v) {
			if f, ok := asFloat(v); ok {
				started = f
			} else {
				started = nil
			}
		} else {
			started = nil
		}
		label := ""
		if PyTruthy(params["label"]) {
			label = fmt.Sprint(params["label"]) // str(params.get("label") or "")
		}
		finished, ok := asFloat(params["finished_at"])
		if !ok || !PyTruthy(params["finished_at"]) {
			finished = float64(time.Now().UnixNano()) / 1e9
		}
		d := spawnTreeSessionDir(orDefault(sessionID, "default"))
		name := time.Unix(int64(finished), int64((finished-float64(int64(finished)))*1e9)).UTC().Format("20060102T150405") + ".json"
		path := filepath.Join(d, name)
		payload := map[string]any{
			"session_id": sessionID, "started_at": started, "finished_at": finished, "label": label, "subagents": subagents,
		}
		b, err := json.Marshal(payload)
		if err != nil {
			return Err(rid, 5000, "spawn_tree.save failed: "+err.Error())
		}
		if err := os.WriteFile(path, b, 0o666); err != nil {
			return Err(rid, 5000, "spawn_tree.save failed: "+err.Error())
		}
		appendSpawnTreeIndex(d, map[string]any{"path": path, "session_id": sessionID, "started_at": started, "finished_at": finished, "label": label, "count": len(subagents)})
		return OK(rid, map[string]any{"path": path, "session_id": sessionID})
	})

	Register("spawn_tree.list", func(c Conn, rid any, params map[string]any) any {
		sessionID := StrParam(params, "session_id", "")
		var roots []string
		if PyTruthy(params["cross_session"]) {
			ents, _ := os.ReadDir(spawnTreesRoot())
			for _, e := range ents {
				if e.IsDir() {
					roots = append(roots, filepath.Join(spawnTreesRoot(), e.Name()))
				}
			}
		} else {
			roots = []string{spawnTreeSessionDir(orDefault(sessionID, "default"))}
		}
		var entries []map[string]any
		for _, d := range roots {
			if indexed := readSpawnTreeIndex(d); len(indexed) > 0 {
				for _, e := range indexed {
					p, _ := e["path"].(string)
					if p != "" {
						if _, err := os.Stat(p); err == nil {
							entries = append(entries, e)
						}
					}
				}
			} else {
				matches, _ := filepath.Glob(filepath.Join(d, "*.json"))
				for _, p := range matches {
					if filepath.Base(p) == spawnTreeIndex {
						continue
					}
					if entry := legacySpawnTreeEntry(p, filepath.Base(d)); entry != nil {
						entries = append(entries, entry)
					}
				}
			}
		}
		sort.SliceStable(entries, func(i, j int) bool {
			return finishedAtKey(entries[i]) > finishedAtKey(entries[j])
		})
		limit := 50
		if v, ok := asFloat(params["limit"]); ok && PyTruthy(params["limit"]) {
			limit = int(v)
		}
		if limit < 0 {
			limit = 0
		}
		if len(entries) > limit {
			entries = entries[:limit]
		}
		if entries == nil {
			entries = []map[string]any{}
		}
		return OK(rid, map[string]any{"entries": entries})
	})

	Register("spawn_tree.load", func(c Conn, rid any, params map[string]any) any {
		rawPath := StrParam(params, "path", "")
		if rawPath == "" {
			return Err(rid, 4000, "path required")
		}
		root, err := filepath.EvalSymlinks(spawnTreesRoot())
		if err != nil {
			root = spawnTreesRoot()
		}
		resolved, err := filepath.EvalSymlinks(rawPath)
		if err != nil {
			// Official Path.resolve() still produces an absolute path for missing files.
			resolved = filepath.Clean(rawPath)
			if !filepath.IsAbs(resolved) {
				if abs, e := filepath.Abs(resolved); e == nil {
					resolved = abs
				}
			}
		}
		rel, err := filepath.Rel(root, resolved)
		if err != nil || strings.HasPrefix(rel, "..") {
			// pathlib.Path.relative_to ValueError (Python 3.12+): single-quoted paths.
			msg := "'" + resolved + "' is not in the subpath of '" + root + "'"
			return Err(rid, 4030, "path outside spawn-trees root: "+msg)
		}
		b, err := os.ReadFile(resolved)
		if err != nil {
			return Err(rid, 5000, "spawn_tree.load failed: "+err.Error())
		}
		var payload any
		if err := json.Unmarshal(b, &payload); err != nil {
			return Err(rid, 5000, "spawn_tree.load failed: "+err.Error())
		}
		if _, ok := payload.(map[string]any); !ok {
			return Err(rid, 5000, "spawn_tree.load failed: snapshot is not a JSON object")
		}
		return OK(rid, payload)
	})
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
