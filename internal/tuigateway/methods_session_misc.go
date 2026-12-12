package tuigateway

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/gitprobe"
	"github.com/syntrofic/hermes-agent-go/internal/checkpoints"
	"github.com/syntrofic/hermes-agent-go/internal/slash"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func init() {
	for _, m := range []string{"session.status", "session.history", "session.save", "session.activate",
		"session.undo", "session.cwd.set", "session.branch", "session.branch_whole", "session.usage",
		"session.context_breakdown", "session.steer", "session.redirect"} {
		Register(m, func(c Conn, rid any, p map[string]any) any { return liveMethod(c, m, rid, p) })
	}
}

func liveMethod(c Conn, op string, rid any, p map[string]any) any {
	correction := op == "session.steer" || op == "session.redirect"
	text := strings.TrimSpace(strOrEmpty(p["text"]))
	if correction && text == "" {
		return Err(rid, 4002, "text is required")
	}
	sid := strOrEmpty(p["session_id"])
	liveMu.Lock()
	ptr := liveByRuntime[sid]
	if ptr == nil || ptr.authoritative && c.Authority == nil {
		liveMu.Unlock()
		return Err(rid, 4001, "session not found")
	}
	s := *ptr
	liveMu.Unlock()
	if correction {
		if op == "session.steer" {
			if !s.Running && len(s.History) > 0 {
				return OK(rid, map[string]any{"status": "rejected", "text": text})
			}
			return Err(rid, 4010, "agent does not support steer")
		}
		return Err(rid, 4010, "agent does not support active-turn redirect")
	}
	if op == "session.activate" {
		out := resumeLivePayload(&s, sid)
		if truthy(p["omit_messages"]) {
			out["messages"] = []any{}
			out["messages_omitted"] = true
		}
		return OK(rid, out)
	}
	db, err := store.Open(store.DefaultPath(s.ProfileHome))
	if err != nil {
		return Err(rid, 5036, "Session storage is unavailable")
	}
	defer db.Close()
	key := s.SessionKey
	switch op {
	case "session.history":
		msgs, err := displayHistory(db, key)
		if err != nil || len(msgs) == 0 && !s.Running && len(s.History) > 0 {
			msgs = s.History
		}
		if msgs == nil {
			msgs = []any{}
		}
		return OK(rid, map[string]any{"count": len(msgs), "messages": msgs})
	case "session.cwd.set":
		if s.Running {
			return Err(rid, 4009, "session busy")
		}
		raw := strings.TrimSpace(strOrEmpty(p["cwd"]))
		if raw == "" {
			return Err(rid, 4016, "cwd required")
		}
		path, err := filepath.Abs(raw)
		st, statErr := os.Stat(path)
		if err != nil || statErr != nil || !st.IsDir() {
			return Err(rid, 4017, "working directory does not exist: "+raw)
		}
		branch, root := gitprobe.LocalMeta(path)
		if _, found, err := db.LookupSession(key); err != nil {
			return Err(rid, 5007, "move failed: "+err.Error())
		} else if found {
			if _, _, err = db.UpdateSessionCWD(key, path, branch, root, true); err != nil {
				return Err(rid, 5007, "move failed: "+err.Error())
			}
		}
		liveMu.Lock()
		ptr.CWD = path
		liveMu.Unlock()
		out := map[string]any{"cwd": path, "branch": branch, "project": nil, "lazy": true, "desktop_contract": desktopBackendContract}
		if c.transport != nil {
			c.transport.workers.Add(1)
			go func() { defer c.transport.workers.Done(); _ = c.emit(sid, "session.info", out) }()
		}
		return OK(rid, out)
	case "session.undo":
		if s.Running {
			return Err(rid, 4009, "session busy")
		}
		if len(s.History) == 0 {
			return OK(rid, map[string]any{"removed": 0})
		}
		turn, err := db.BeginResumeTurn(key)
		if err != nil {
			return Err(rid, 4009, "session busy")
		}
		defer turn.Release()
		n, err := turn.Rewind(store.RewindTarget{Undo: 1})
		if err != nil {
			return Err(rid, 5008, "undo: "+err.Error())
		}
		msgs, err := displayHistory(db, key)
		if err != nil {
			return Err(rid, 5008, "undo: "+err.Error())
		}
		liveMu.Lock()
		ptr.History = msgs
		liveMu.Unlock()
		return OK(rid, map[string]any{"removed": n})
	case "session.branch", "session.branch_whole":
		return branchLive(db, rid, s, p, op == "session.branch_whole")
	case "session.save":
		return saveLive(db, rid, s)
	}
	var calls, input, output int
	var last float64
	_ = db.SQL.QueryRow(`SELECT coalesce(api_call_count,0),coalesce(input_tokens,0),coalesce(output_tokens,0),coalesce(last_activity_at,started_at) FROM sessions WHERE id=?`, key).Scan(&calls, &input, &output, &last)
	if op == "session.usage" {
		return OK(rid, map[string]any{"calls": calls, "input": input, "output": output, "total": input + output, "nous_route": strOrEmpty(s.options["provider"]) == "nous"})
	}
	if op == "session.context_breakdown" {
		categories := []any{}
		total := 0
		for _, role := range []string{"user", "assistant", "tool"} {
			n := 0
			for _, raw := range s.History {
				m, _ := raw.(map[string]any)
				if m["role"] == role {
					n += (utf8.RuneCountInString(strOrEmpty(m["text"])) + 3) / 4
				}
			}
			if n > 0 {
				categories = append(categories, map[string]any{"name": role, "tokens": n})
				total += n
			}
		}
		source := "provider_usage"
		if total > 0 {
			source = "estimate"
		}
		return OK(rid, map[string]any{"model": s.Model, "categories": categories, "context_max": 0, "context_percent": 0, "context_used": total, "estimated_total": total, "context_estimated": total > 0, "context_source": source})
	}
	env := liveSlashEnv(s)
	env.Tokens = input + output
	if last > 0 {
		env.LastActivity = time.Unix(int64(last), 0).Format("2006-01-02 15:04")
	}
	out := slash.Dispatch("/status", env)
	return OK(rid, map[string]any{"output": strings.Replace(out.Output, "Hermes CLI Status", "Hermes TUI Status", 1)})
}

func liveSlashEnv(s liveSession) *slash.Env {
	return &slash.Env{CLI: true, SessionID: s.SessionKey, Title: s.Title, HomeDisplay: s.ProfileHome,
		CheckpointManager: checkpoints.New(s.ProfileHome, s.CWD, truthy(s.options["checkpoints"])),
		AgentRunning: s.Running, WorkingDir: s.CWD, Provider: strOrEmpty(s.options["provider"]),
		Model: s.Model, MessageCount: len(s.History), Created: time.Unix(int64(s.CreatedAt), 0).Format("2006-01-02 15:04")}
}

func saveLive(db *store.DB, rid any, s liveSession) any {
	snapshot, err := db.ExportSessionJSON(s.SessionKey, false)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Err(rid, 5011, "failed to save session: "+err.Error())
	}
	if snapshot == "" {
		raw, err := json.Marshal(map[string]any{"id": s.SessionKey, "model": s.Model, "started_at": s.CreatedAt, "system_prompt": "", "messages": s.History})
		if err != nil {
			return Err(rid, 5011, "failed to serialize session")
		}
		snapshot = string(raw)
	}
	dir := filepath.Join(s.ProfileHome, "sessions", "saved")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return Err(rid, 5011, "failed to save: "+err.Error())
	}
	base := "hermes_conversation_" + time.Now().Format("20060102_150405")
	path := filepath.Join(dir, base+".json")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_EXCL|os.O_CREATE, 0600)
	if os.IsExist(err) {
		f, err = os.CreateTemp(dir, base+"_*.json")
	}
	if err != nil {
		return Err(rid, 5011, fmt.Sprintf("failed to save %s: %v", path, err))
	}
	path = f.Name()
	_, err = f.WriteString(snapshot + "\n")
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		_ = os.Remove(path)
		return Err(rid, 5011, "failed to save "+path)
	}
	return OK(rid, map[string]any{"file": path})
}

var branchLock sync.Mutex

func branchLive(db *store.DB, rid any, s liveSession, p map[string]any, omit bool) any {
	branchLock.Lock()
	defer branchLock.Unlock()
	nonce := strings.TrimSpace(strOrEmpty(p["idempotency_key"]))
	var child *liveSession
	if nonce != "" {
		liveMu.Lock()
		for _, existing := range liveByRuntime {
			if existing.ProfileHome == s.ProfileHome && existing.branchParent == s.SessionKey && existing.branchNonce == nonce && time.Since(existing.branchTime) < 10*time.Minute {
				child = existing
				child.branchTime = time.Now()
				break
			}
		}
		liveMu.Unlock()
	}
	if child == nil {
		row, err := db.BranchDisplay(s.SessionKey, mintStoredKey(), strOrEmpty(p["name"]), s.CWD, intParam(p, "count", 0))
		if errors.Is(err, sql.ErrNoRows) {
			return Err(rid, 4008, "nothing to branch — send a message first")
		}
		if err != nil {
			return Err(rid, 5008, "branch failed: "+err.Error())
		}
		child, err = materializeSession(row.ID, s.options)
		if err != nil {
			return Err(rid, 5000, "agent init failed on branch: "+err.Error())
		}
		liveMu.Lock()
		child.branchTime, child.branchParent, child.branchNonce = time.Now(), s.SessionKey, nonce
		liveMu.Unlock()
	}
	liveMu.Lock()
	defer liveMu.Unlock()
	out := map[string]any{"session_id": child.RuntimeID, "stored_session_id": child.SessionKey, "title": child.Title, "parent": s.SessionKey,
		"message_count": len(child.History), "info": lazyCreateInfo(child.CWD, child.Model)}
	if omit {
		out["messages_omitted"] = true
	} else {
		out["messages"] = child.History
	}
	return OK(rid, out)
}
