package tuigateway

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/agent"
	"github.com/syntrofic/hermes-agent-go/internal/approvals"
	"github.com/syntrofic/hermes-agent-go/internal/estop"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func authorityPrincipal() string { return fmt.Sprintf("uid:%d", os.Getuid()) }

func (a *Authority) reference(key string) map[string]any {
	return map[string]any{"profile_id": a.Profile, "session_id": key}
}
func (a *Authority) receipt(r store.GatewayAdmission) map[string]any {
	var outcome any
	if r.Outcome != "" {
		outcome = r.Outcome
	}
	return map[string]any{"admission_id": r.ID, "ref": a.reference(r.SessionID), "sequence": r.Sequence,
		"status": r.Status, "outcome": outcome, "authority_epoch": r.Epoch, "execution_generation": r.Generation}
}
func (c Conn) turnRequest(method string, id any, p map[string]any) (any, bool) {
	switch method {
	case "prompt.submit", "prompt.receipt", "session.events.since", "session.interrupt", "approval.respond":
	default:
		return nil, false
	}
	a := c.Authority
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closing || a.ctx.Err() != nil {
		return refused(id, "gateway_draining", ""), true
	}
	key := strOrEmpty(p["session_id"])
	if method == "prompt.receipt" {
		db, err := store.OpenReadOnly(store.DefaultPath(a.Profile))
		if err != nil {
			return refused(id, "storage_unavailable", ""), true
		}
		defer db.Close()
		r, err := db.GatewayReceipt(key, authorityPrincipal(), strOrEmpty(p["admission_id"]))
		if err != nil {
			return refused(id, "admission_not_found", "admission_id"), true
		}
		return OK(id, a.receipt(r)), true
	}
	s := a.sessions[key]
	if s == nil {
		return refused(id, "session_not_found", "session_id"), true
	}
	if _, ok := s.viewers[c.peer]; !ok {
		return refused(id, "not_attached", "session_id"), true
	}
	switch method {
	case "approval.respond":
		generation, ok := ownerCounter(p["execution_generation"])
		if !ok {
			return refused(id, "invalid_params", "execution_generation"), true
		}
		if generation != s.generation {
			return refused(id, "stale_execution", "execution_generation"), true
		}
		promptID := strOrEmpty(p["prompt_id"])
		choice := strOrEmpty(p["choice"])
		if approvals.Received(a.Profile, key, promptID) {
			approvals.Resolve(a.Profile, key, choice, promptID, false, "")
			return OK(id, map[string]any{"status": "resolved", "prompt_id": promptID}), true
		}
		return OK(id, map[string]any{"status": "already_resolved", "prompt_id": promptID}), true
	case "session.events.since":
		start := int64(asInt(p["last_sequence"], asInt(p["last_seen"], 0)))
		if start < 0 {
			return refused(id, "invalid_params", "last_sequence"), true
		}
		oldest := s.sequence - int64(len(s.events))
		epoch := strOrEmpty(p["replay_epoch"])
		truncated := start < oldest || start > s.sequence || epoch != "" && epoch != a.Instance
		events := []json.RawMessage{}
		if !truncated {
			events = append(events, s.events[start-oldest:]...)
		}
		open := []any{}
		for _, pending := range approvals.List(a.Profile, key) {
			open = append(open, map[string]any{
				"id": pending.RequestID, "method": "approval",
				"params": approvalRequestParams(pending),
			})
		}
		return OK(id, map[string]any{"events": events, "latest_seq": s.sequence, "last_sequence": s.sequence, "epoch": a.Instance,
			"replay_epoch": a.Instance, "count": len(events), "truncated": truncated, "snapshot_required": truncated, "open_requests": open}), true
	case "session.interrupt":
		generation := int64(asInt(p["execution_generation"], -1))
		if generation != s.generation {
			return refused(id, "stale_execution", "execution_generation"), true
		}
		state := "idle"
		if s.cancel != nil {
			s.cancel()
			state = "running"
		}
		return OK(id, map[string]any{"ref": a.reference(key), "authority_epoch": a.Epoch, "instance_id": a.Instance,
			"revision": s.revision, "execution_generation": s.generation, "execution_state": state}), true
	default:
		if s.live.Source == "kanban" {
			return refused(id, "permission_denied", "session_id"), true
		}
		return a.submit(s, key, id, p, nil, c), true
	}
}

type admissionRunner func(context.Context, io.Writer, io.Writer, agent.OneshotOpts, store.GatewayAdmission) int

func (a *Authority) submit(s *ownerSession, key string, id any, p map[string]any, runner admissionRunner, conn ...Conn) any {
	text, ok := p["text"].(string)
	if !ok || strings.TrimSpace(text) == "" {
		return refused(id, "invalid_params", "text")
	}
	request := strOrEmpty(p["input_id"])
	if request == "" {
		request = strOrEmpty(p["submission_id"])
	}
	if request == "" {
		request = NewReplayEpoch()
	}
	db, err := store.Open(store.DefaultPath(a.Profile))
	if err != nil {
		return refused(id, "storage_unavailable", "")
	}
	handoff := false
	defer func() {
		if !handoff {
			db.Close()
		}
	}()
	principal := authorityPrincipal()
	prior, err := db.GatewayRetry(key, principal, request)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return refused(id, "storage_unavailable", "")
	}
	images, media, reason := admissionImages(a.Profile, p["attachments"], prior)
	if reason != "" {
		return refused(id, reason, "attachments")
	}
	raw, _ := json.Marshal(admissionIdentity(p, media))
	digest := fmt.Sprintf("%x", sha256.Sum256(raw))
	if err == nil {
		if prior.Digest != digest {
			return refused(id, "admission_conflict", "input_id")
		}
		return OK(id, a.receipt(prior))
	}
	if s.cancel != nil {
		return refused(id, "session_busy", "")
	}
	if notice := estop.Reply(a.Profile); notice != "" {
		return ErrData(id, 4009, notice, map[string]any{"reason": "paused"})
	}
	lease, err := db.BeginResumeTurn(key)
	if err != nil {
		return refused(id, "session_busy", "")
	}
	record, err := lease.Admit(principal, request, digest, text, a.Epoch, media...)
	if err != nil {
		lease.Release()
		return refused(id, "admission_conflict", "input_id")
	}
	liveMu.Lock()
	s.live.Running = true
	opts := agent.OneshotOpts{
		Images: images, Source: s.live.Source, ProfileHome: a.Profile,
		Turn: lease, Query: text, ResumeID: key, VaultUnlockOwner: key, ChatState: s.live.ToolState, CWD: s.live.CWD, Model: s.live.Model,
		Provider: strOrEmpty(s.params["provider"]), BaseURL: strOrEmpty(s.params["base_url"]),
		APIKey: strOrEmpty(s.params["api_key"]), Reasoning: strOrEmpty(s.params["reasoning"]),
		Checkpoints: truthy(s.params["checkpoints"]),
	}
	liveMu.Unlock()
	if len(conn) > 0 {
		conn[0].bindMCP(&opts, a.Profile)
	}
	attachDesktopOwnerTransport(s, conn)
	if s.live.Source == "desktop" {
		bridge := newDesktopBridge(Conn{}, s.live)
		opts.Desktop = bridge
		opts.VaultPrompt = bridge.VaultPrompt
		opts.VaultApproval = bridge.VaultApproval
		opts.ComputerApproval = bridge.ComputerApproval
		opts.Approval = bridge.CommandApproval
	}
	if turns, err := strconv.Atoi(fmt.Sprint(s.params["max_turns"])); err == nil {
		opts.MaxTurns = turns
	}
	if sets, ok := s.params["toolsets"].([]any); ok {
		names := []string{}
		for _, it := range sets {
			if v, ok := it.(string); ok {
				names = append(names, v)
			}
		}
		opts.Toolsets = strings.Join(names, ",")
		if len(names) == 0 {
			opts.RestrictTools = true
		}
	}
	if truthy(s.params["safe_mode"]) {
		opts.RestrictTools = true
	}
	ctx, cancel := context.WithCancel(a.ctx)
	s.cancel = cancel
	s.generation, s.admission = record.Generation, record.ID
	s.revision++
	handoff = true
	a.turns.Add(1)
	go a.runAdmission(ctx, cancel, s, record, opts, db, runner)
	return OK(id, a.receipt(record))
}

func attachDesktopOwnerTransport(s *ownerSession, conn []Conn) {
	if s == nil || s.live == nil || s.live.Source != "desktop" || len(conn) == 0 {
		return
	}
	liveMu.Lock()
	defer liveMu.Unlock()
	attachSessionTransportLocked(s.live, conn[0].transport)
}

func (a *Authority) runAdmission(ctx context.Context, cancel context.CancelFunc, s *ownerSession, r store.GatewayAdmission, opts agent.OneshotOpts, db *store.DB, runner admissionRunner) {
	defer a.turns.Done()
	defer cancel()
	defer db.Close()
	var answer, diagnostics bytes.Buffer
	a.publish(s, r, "message.start", map[string]any{"text": opts.Query})
	opts.OnDelta = func(text string) {
		if ctx.Err() == nil {
			a.publish(s, r, "message.delta", map[string]any{"text": text})
		}
	}
	var rc int
	if runner == nil {
		rc = agent.RunOneshot(ctx, &answer, &diagnostics, opts)
	} else {
		rc = runner(ctx, &answer, &diagnostics, opts, r)
	}
	status, outcome := "complete", "completed"
	text := strings.TrimSuffix(answer.String(), "\n")
	if rc != 0 {
		status, outcome = "error", "failed"
		if ctx.Err() != nil {
			status, outcome = "interrupted", "interrupted"
		}
	}
	// The durable receipt and lease must be settled before another viewer can
	// start a turn in response to message.complete.
	if err := opts.Turn.FinishAdmission(r, outcome); err != nil {
		status = "error"
	}
	_ = opts.Turn.Release()
	payload := map[string]any{"text": text, "status": status, "admission_id": r.ID}
	if status == "error" {
		// Provider HTTP bodies can contain credentials. Do not put them on
		// the event bus or in the retained event ring.
		payload["error"] = "The model request failed. Check the configured model and provider."
	}
	a.mu.Lock()
	s.cancel = nil
	s.revision++
	liveMu.Lock()
	s.live.Running = false
	liveMu.Unlock()
	peers, frame := a.retain(s, r, "message.complete", payload)
	a.mu.Unlock()
	broadcast(peers, frame)
}

func (a *Authority) retain(s *ownerSession, r store.GatewayAdmission, kind string, payload map[string]any) ([]*ownerPeer, json.RawMessage) {
	s.sequence++
	frame, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "event", "params": map[string]any{
		"session_id": r.SessionID, "authority_epoch": a.Epoch, "execution_generation": r.Generation, "admission_id": r.ID,
		"seq": s.sequence, "replay_epoch": a.Instance, "type": kind, "payload": payload}})
	s.events = append(s.events, frame)
	s.replayBytes += len(frame)
	for len(s.events) > 1024 || s.replayBytes > 4<<20 {
		s.replayBytes -= len(s.events[0])
		s.events[0] = nil
		s.events = s.events[1:]
	}
	peers := make([]*ownerPeer, 0, len(s.viewers))
	for peer := range s.viewers {
		if peer != nil {
			peers = append(peers, peer)
		}
	}
	return peers, frame
}

func (a *Authority) publish(s *ownerSession, r store.GatewayAdmission, kind string, payload map[string]any) {
	a.mu.Lock()
	peers, frame := a.retain(s, r, kind, payload)
	a.mu.Unlock()
	broadcast(peers, frame)
}
func broadcast(peers []*ownerPeer, frame json.RawMessage) {
	for _, peer := range peers {
		_ = peer.send(frame)
	}
}
