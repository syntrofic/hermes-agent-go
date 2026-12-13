package tuigateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/agent"
	"github.com/syntrofic/hermes-agent-go/internal/approvals"
	"github.com/syntrofic/hermes-agent-go/internal/estop"
	"github.com/syntrofic/hermes-agent-go/internal/store"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
	"github.com/syntrofic/hermes-agent-go/internal/vault"
)

// The legacy protocol addresses a runtime ID. A stored key remains stable
// across reconnects. The provider's history comes from the lease, never from
// the client-facing projection below.
func displayHistory(db *store.DB, key string) ([]any, error) {
	out := []any{}
	ids := db.ResumeLineageIDs(key)
	if len(ids) == 0 {
		ids = []string{key}
	}
	for _, id := range ids {
		rows, err := db.ListDisplayMessages(id)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if r.DisplayKind == "hidden" || r.CompressedSummary {
				continue
			}
			m := map[string]any{"role": r.Role}
			switch r.Role {
			case "user", "assistant":
				if strings.TrimSpace(r.Content) == "" && r.Reasoning == "" && r.ReasoningContent == "" {
					continue
				}
				m["text"], m["row_id"] = r.Content, r.ID
				if r.Reasoning != "" {
					m["reasoning"] = r.Reasoning
				}
				if r.ReasoningContent != "" {
					m["reasoning_content"] = r.ReasoningContent
				}
				if r.DisplayKind != "" {
					m["display_kind"] = r.DisplayKind
				}
			case "tool":
				name := r.ToolName
				if name == "" {
					name = "tool"
				}
				m["name"], m["context"] = name, ""
				if r.ToolCallID != "" {
					m["tool_call_id"] = r.ToolCallID
				}
				switch name {
				case "write_file", "patch", "skill_manage", "clarify":
					m["content"] = r.Content
				}
			default:
				continue
			}
			if r.Timestamp > 0 {
				m["timestamp"] = r.Timestamp
			}
			if r.DisplayMetadata != "" && json.Valid([]byte(r.DisplayMetadata)) {
				m["display_metadata"] = json.RawMessage(r.DisplayMetadata)
			}
			out = append(out, m)
		}
	}
	return out, nil
}

func (c Conn) emit(sid, kind string, payload map[string]any) error {
	return c.peer.send(map[string]any{"jsonrpc": "2.0", "method": "event", "params": map[string]any{
		"session_id": sid, "type": kind, "payload": payload}})
}

func submitLivePrompt(c Conn, rid any, p map[string]any) any {
	sid := strings.TrimSpace(strOrEmpty(p["session_id"]))
	liveMu.Lock()
	s := liveByRuntime[sid]
	if s == nil || s.authoritative || c.transport == nil || c.Authority != nil {
		liveMu.Unlock()
		return Err(rid, 4001, "session not found")
	}
	if p["_turn_author"] != nil {
		liveMu.Unlock()
		return Err(rid, 4124, "turn author is stamped by the gateway, never by a client")
	}
	text := strOrEmpty(p["text"])
	if strings.TrimSpace(text) == "" && len(s.AttachedImages) == 0 {
		liveMu.Unlock()
		return Err(rid, 4002, "text is required")
	}
	if s.Running {
		liveMu.Unlock()
		return Err(rid, 4009, "session busy")
	}
	attachSessionTransportLocked(s, c.transport)
	if notice := estop.Reply(s.ProfileHome); notice != "" {
		liveMu.Unlock()
		return Err(rid, 4009, notice)
	}
	if s.ToolState == nil {
		s.ToolState = tools.NewSessionState()
	}
	ctx, cancel := context.WithCancel(c.transport.ctx)
	s.cancel, s.Running = cancel, true
	rowID, profile := s.SessionKey, s.ProfileHome
	if profile == "" {
		profile = hermesHomeDir()
	}
	opts := agent.OneshotOpts{Query: text, ResumeID: s.SessionKey, ChatState: s.ToolState, CWD: s.CWD, Model: s.Model,
		Provider: strOrEmpty(s.options["provider"]), Reasoning: strOrEmpty(s.options["reasoning"]), RestrictTools: truthy(s.options["safe_mode"]),
		Source: s.Source, ProfileHome: profile, Checkpoints: truthy(s.options["checkpoints"])}
	if s.Source == "desktop" {
		bridge := newDesktopBridge(c, s)
		opts.Desktop = bridge
		opts.ComputerApproval = bridge.ComputerApproval
		opts.Approval = bridge.CommandApproval
	}
	c.bindMCP(&opts, profile)
	if sets, ok := s.options["toolsets"].([]any); ok {
		var names []string
		for _, value := range sets {
			if name := strOrEmpty(value); name != "" {
				names = append(names, name)
			}
		}
		opts.Toolsets = strings.Join(names, ",")
	}
	liveMu.Unlock()
	started := false
	var db *store.DB
	defer func() {
		if !started {
			if opts.Turn != nil {
				_ = opts.Turn.Release()
			}
			if db != nil {
				db.Close()
			}
			cancel()
			finishLegacy(s, nil)
		}
	}()
	var err error
	db, err = store.Open(store.DefaultPath(profile))
	if err != nil {
		return Err(rid, 5036, "Session storage is unavailable")
	}
	draftWriteMu.Lock()
	err = ensureDraft(db, s)
	draftWriteMu.Unlock()
	if err != nil {
		return Err(rid, 5036, "Could not save session")
	}
	opts.Turn, err = db.BeginResumeTurn(rowID)
	if err != nil {
		return Err(rid, 4009, "session busy")
	}
	liveMu.Lock()
	queued, counter := s.AttachedImages, s.ImageCounter
	opts.Images, err = takeSessionImages(s)
	liveMu.Unlock()
	if err != nil {
		return Err(rid, 4002, "Invalid image attachment")
	}
	if refusal := editBeforeSubmit(opts.Turn, rid, p); refusal != nil {
		liveMu.Lock()
		s.AttachedImages = append(queued, s.AttachedImages...)
		s.ImageCounter += counter
		liveMu.Unlock()
		return refusal
	}
	started = true
	c.transport.workers.Add(1)
	go func() {
		defer c.transport.workers.Done()
		defer cancel()
		defer db.Close()
		var answer bytes.Buffer
		if c.emit(sid, "message.start", map[string]any{"text": text}) != nil {
			cancel()
		}
		opts.OnDelta = func(part string) {
			if ctx.Err() == nil && c.emit(sid, "message.delta", map[string]any{"text": part}) != nil {
				cancel()
			}
		}
		rc := agent.RunOneshot(ctx, &answer, io.Discard, opts)
		history, historyErr := displayHistory(db, rowID)
		releaseErr := opts.Turn.Release()
		payload := map[string]any{"text": strings.TrimSuffix(answer.String(), "\n"), "status": "complete"}
		if ctx.Err() != nil {
			payload["status"] = "interrupted"
		} else if rc != 0 || historyErr != nil || releaseErr != nil {
			payload["status"] = "error"
			payload["error"] = "The model request failed. Check the configured model and provider."
		}
		finishLegacy(s, history)
		_ = c.emit(sid, "message.complete", payload)
	}()
	return OK(rid, map[string]any{"status": "streaming"})
}

func finishLegacy(s *liveSession, history []any) {
	liveMu.Lock()
	s.cancel, s.Running = nil, false
	if history != nil {
		s.History = history
	}
	closed := liveByRuntime[s.RuntimeID] != s
	state := s.ToolState
	profile, sessionID := s.ProfileHome, s.SessionKey
	liveMu.Unlock()
	if closed {
		approvals.ReleaseSession(profile, sessionID)
		tools.ReleaseComputerUse(profile, sessionID)
		vault.ReleaseProfileSession(profile, sessionID)
		if state != nil {
			state.ReleaseProcesses()
		}
	}
}

func editBeforeSubmit(turn *store.ResumeTurn, rid any, p map[string]any) any {
	target := store.RewindTarget{UID: strOrEmpty(p["truncate_before_message_id"]),
		AllowEmpty: truthy(p["confirm_empty_truncate"]), AllowDeep: truthy(p["confirm_deep_truncate"])}
	present := false
	for _, name := range []string{"truncate_before_row_id", "truncate_before_user_ordinal", "truncate_before_message_id"} {
		if p[name] == nil {
			continue
		}
		present = true
		if name == "truncate_before_message_id" {
			if target.UID == "" {
				return Err(rid, 4018, "truncation target not found; refresh the session history")
			}
			continue
		}
		n, err := strconv.ParseInt(fmt.Sprint(p[name]), 10, 64)
		if err != nil {
			return Err(rid, 4004, name+" must be an integer")
		}
		if name == "truncate_before_row_id" {
			if n < 1 {
				return Err(rid, 4018, "truncation target not found; refresh the session history")
			}
			target.RowID = n
		} else {
			ordinal := int(n)
			target.Ordinal = &ordinal
		}
	}
	if !present {
		if truthy(p["confirm_truncate"]) {
			return Err(rid, 4004, "confirm_truncate requires truncate_before_user_ordinal, truncate_before_message_id, or truncate_before_row_id")
		}
		return nil
	}
	if !truthy(p["confirm_truncate"]) {
		return Err(rid, 4029, "truncation parameters require confirm_truncate=true; an ordinary prompt.submit must not drop session history (update your Hermes client if a rewind was intended)")
	}
	_, err := turn.Rewind(target)
	var refusal *store.RewindRefusal
	if errors.As(err, &refusal) {
		return Err(rid, refusal.Code, refusal.Message)
	}
	if err != nil {
		return Err(rid, 5008, "cannot rewind session")
	}
	return nil
}
