package tuigateway

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/approvals"
	"github.com/syntrofic/hermes-agent-go/internal/store"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
	"github.com/syntrofic/hermes-agent-go/internal/vault"
)

//go:embed contracts/owner.json
var ownerCatalog []byte

type ownerShape struct{ Fields, Required []string }

var catalog struct {
	Methods       map[string]ownerShape `json:"x-canonical-methods"`
	Requests      []string              `json:"x-server-requests"`
	Notifications []string              `json:"x-notifications"`
	Namespaces    []string              `json:"x-canonical-namespaces"`
}

func init() {
	if err := json.Unmarshal(ownerCatalog, &catalog); err != nil {
		panic(err)
	}
}

type Authority struct {
	kanbanWorkerArgv  []string
	turns             sync.WaitGroup
	closing           bool
	ctx               context.Context
	Profile, Instance string
	Epoch             int64
	mu                sync.Mutex
	sessions          map[string]*ownerSession
	creates           map[string]createRecord
}
type ownerPeer struct {
	send func(any) error
}
type createRecord struct {
	digest [32]byte
	key    string
}
type ownerSession struct {
	admission                      string
	replayBytes                    int
	live                           *liveSession
	params                         map[string]any
	generation, revision, sequence int64
	viewers                        map[*ownerPeer]string
	events                         []json.RawMessage
	cancel                         context.CancelFunc
}

// NewAuthority is scoped to one profile and owner lifetime. Direct dashboard
// connections and stdio retain the legacy method contracts.
func NewAuthority(ctx context.Context, profile, instance string) (*Authority, error) {
	db, err := store.Open(store.DefaultPath(profile))
	if err != nil {
		return nil, err
	}
	defer db.Close()
	a := &Authority{ctx: ctx, Profile: profile, Instance: instance, sessions: map[string]*ownerSession{}, creates: map[string]createRecord{}}
	owner, err := db.StartGatewayOwner(profile, instance)
	a.Epoch = owner.Epoch
	if err != nil {
		return nil, err
	}
	return a, nil
}

func (a *Authority) dropPeer(p *ownerPeer) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, s := range a.sessions {
		delete(s.viewers, p)
	}
}
func (a *Authority) Close() {
	a.mu.Lock()
	a.closing = true
	for _, s := range a.sessions {
		if s.cancel != nil {
			s.cancel()
		}
	}
	a.mu.Unlock()
	a.turns.Wait()
	a.mu.Lock()
	defer a.mu.Unlock()
	for key, s := range a.sessions {
		if s.cancel != nil {
			s.cancel()
		}
		liveMu.Lock()
		if liveByKey[key] == s.live {
			delete(liveByKey, key)
		}
		if liveByRuntime[key] == s.live {
			delete(liveByRuntime, key)
		}
		state := s.live.ToolState
		profile := s.live.ProfileHome
		liveMu.Unlock()
		approvals.ReleaseSession(a.Profile, key)
		vault.ReleaseProfileSession(a.Profile, key)
		tools.ReleaseComputerUse(profile, key)
		if state != nil {
			state.ReleaseProcesses()
		}
	}
}

func refused(id any, reason, field string) any {
	data := map[string]any{"reason": reason}
	if field != "" {
		data["field"] = field
	}
	return ErrData(id, 4001, reason, data)
}

var sources = []string{"acp", "cli", "gui", "oneshot", "tool", "tui"}

func (c Conn) ownerRequest(method string, id any, p map[string]any) (any, bool) {
	spec, defined := catalog.Methods[method]
	if !defined {
		return nil, false
	}
	for k := range p {
		if !slices.Contains(spec.Fields, k) {
			return refused(id, "invalid_params", k), true
		}
	}
	for _, k := range spec.Required {
		if _, ok := p[k]; !ok {
			return refused(id, "invalid_params", k), true
		}
	}
	a := c.Authority
	if profile := strOrEmpty(p["profile"]); profile != "" && profile != a.Profile && profile != "default" {
		return refused(id, "profile_mismatch", "profile"), true
	}
	if !c.ownerAllows(method, p) {
		return refused(id, "permission_denied", ""), true
	}
	if response, handled := c.ownerUtility(method, id, p); handled {
		return response, true
	}
	switch method {
	case "kanban.run":
		return c.kanbanRun(id, p), true
	case "runtime.describe":
		fields := slices.DeleteFunc(slices.Clone(catalog.Methods["session.create"].Fields), func(f string) bool { return f == "profile" || f == "hidden" })
		return OK(id, map[string]any{"profile_id": a.Profile, "instance_id": a.Instance, "authority_epoch": a.Epoch,
			"capabilities": []string{"local-cli-create-v1", "client-activity-v1"}, "session_create": map[string]any{"sources": sources, "parameters": fields}, "skin": DefaultSkin()}), true
	case "session.mutate", "prompt.resolve_unknown":
		return c.ownerEdit(method, id, p), true
	case "session.create", "session.resume", "session.detach", "session.info":
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.closing || a.ctx.Err() != nil {
			return refused(id, "gateway_draining", ""), true
		}
		return a.sessionRequest(c.peer, method, id, p, c.OwnerCapabilities == nil || c.OwnerCapabilities["session:create"]), true
	}
	return c.turnRequest(method, id, p)
}

func (a *Authority) sessionRequest(peer *ownerPeer, method string, id any, p map[string]any, mayCreate bool) any {
	key := strOrEmpty(p["session_id"])
	if method == "session.detach" {
		s := a.sessions[key]
		sub := strOrEmpty(p["subscription_id"])
		match := s != nil && sub != "" && s.viewers[peer] == sub
		if match {
			delete(s.viewers, peer)
		}
		return OK(id, map[string]any{"detached": match})
	}
	db, err := store.Open(store.DefaultPath(a.Profile))
	if err != nil {
		return refused(id, "storage_unavailable", "")
	}
	defer db.Close()
	var row store.Session
	var found bool
	opts := map[string]any{}
	if method == "session.create" {
		source := strOrEmpty(p["source"])
		if source == "" {
			source = "cli"
		}
		if !slices.Contains(sources, source) {
			return refused(id, "invalid_params", "source")
		}
		req := strOrEmpty(p["request_id"])
		raw, _ := json.Marshal(p)
		digest := sha256.Sum256(raw)
		if rec, ok := a.creates[req]; ok && req != "" {
			if rec.digest != digest {
				return refused(id, "admission_conflict", "request_id")
			}
			key = rec.key
			row, found, err = db.LookupSession(key)
			if !found || err != nil {
				return refused(id, "session_not_found", "")
			}
		} else {
			cwd := resolveCreateCWD(p)
			if path := strOrEmpty(p["cwd"]); path != "" {
				st, err := os.Stat(path)
				if err != nil || !st.IsDir() || !filepath.IsAbs(path) {
					return refused(id, "invalid_params", "cwd")
				}
			}
			if raw, ok := p["client_env"]; ok && raw != nil {
				m, ok := raw.(map[string]any)
				if !ok || len(m) > 256 {
					return refused(id, "invalid_params", "client_env")
				}
				size := 0
				for k, v := range m {
					value, ok := v.(string)
					size += len(k) + len(value)
					if !ok || size > 256*1024 {
						return refused(id, "invalid_params", "client_env")
					}
				}
			}
			title := strings.TrimSpace(strOrEmpty(p["title"]))
			if title != "" {
				title, err = store.SanitizeTitle(title)
				if err != nil {
					return refused(id, "invalid_params", "title")
				}
				row, found, err = db.ResolveResume(title, "", false, true)
				if err != nil {
					return refused(id, "storage_unavailable", "")
				}
			}
			if !found {
				if source == "gui" {
					source = "desktop"
				}
				model := strOrEmpty(p["model"])
				if model == "" {
					model = defaultModelName()
				}
				row = store.Session{ID: mintStoredKey(), Source: source, CreatedSource: source, Title: title, CWD: cwd, Model: model, StartedAt: float64(time.Now().UnixNano()) / 1e9}
				if saved, ok := p["row_cwd"].(string); ok {
					row.CWD = saved
				}
				storedID, e := db.ReserveGatewaySession(a.sessionOwner(), row, req, hex.EncodeToString(digest[:]), p, truthy(p["hidden"]))
				if e != nil {
					return sessionOwnerError(id, e, nil)
				}
				row, found, err = db.LookupSession(storedID)
				if err != nil {
					return refused(id, "storage_unavailable", "")
				}
				if !found {
					return refused(id, "not_found", "")
				}
				opts = p
			}
			key = row.ID
			if req != "" {
				a.creates[req] = createRecord{digest, key}
			}
		}
	} else {
		if key == "" && method == "session.resume" {
			row, found, err = db.ResolveResume(strOrEmpty(p["title"]), strOrEmpty(p["workspace"]), truthy(p["latest"]), true)
			key = row.ID
		} else {
			row, found, err = db.LookupSession(key)
		}
		if err != nil || !found {
			return refused(id, "not_found", "")
		}
	}
	policy, pending, err := db.GatewaySessionSnapshot(a.sessionOwner(), row, method != "session.info" && mayCreate)
	if err != nil {
		return sessionOwnerError(id, err, nil)
	}
	if policy == nil && !mayCreate {
		return refused(id, "permission_denied", "")
	}
	if len(opts) == 0 && policy != nil {
		opts = policy
	}
	s := a.sessions[key]
	if s == nil {
		live := &liveSession{authoritative: true, RuntimeID: key, SessionKey: key, Source: row.Source, Title: row.Title, CWD: row.CWD,
			Model: row.Model, CreatedAt: row.StartedAt, ProfileHome: a.Profile, ToolState: tools.NewSessionState()}
		if path := strOrEmpty(opts["cwd"]); path != "" {
			live.CWD = path
		}
		s = &ownerSession{live: live, params: opts, viewers: map[*ownerPeer]string{}}
		err = db.SQL.QueryRow("SELECT runtime_revision,runtime_generation FROM sessions WHERE id=?", key).Scan(&s.revision, &s.generation)
		if err != nil {
			return refused(id, "storage_unavailable", "")
		}
		a.sessions[key] = s
		liveMu.Lock()
		liveByRuntime[key], liveByKey[key] = live, live
		liveMu.Unlock()
	}
	liveMu.Lock()
	info := lazyCreateInfo(s.live.CWD, s.live.Model)
	liveMu.Unlock()
	delete(info, "desktop_contract")
	info["desktop_protocol"] = "hermes-gateway-v1"
	info["source"], info["profile_id"], info["title"], info["started_at"] = row.Source, a.Profile, row.Title, row.StartedAt
	if provider := strOrEmpty(s.params["provider"]); provider != "" {
		info["provider"] = provider
	}
	if method == "session.info" {
		info["session_id"] = key
		info["running"] = s.cancel != nil
		info["pending"] = a.pendingReceipts(pending)
		return OK(id, info)
	}
	rows, err := db.ListMessages(key)
	if err != nil {
		return refused(id, "storage_unavailable", "")
	}
	messages := make([]any, 0, len(rows))
	for _, r := range rows {
		if r.Role == "system" {
			continue
		}
		m := map[string]any{"role": r.Role, "content": r.Content, "row_id": r.ID, "timestamp": r.Timestamp}
		if r.ToolName != "" {
			m["tool_name"] = r.ToolName
		}
		if r.ToolCallID != "" {
			m["tool_call_id"] = r.ToolCallID
		}
		if r.ToolCalls != "" && json.Valid([]byte(r.ToolCalls)) {
			m["tool_calls"] = json.RawMessage(r.ToolCalls)
		}
		messages = append(messages, m)
	}
	liveMu.Lock()
	s.live.History = messages
	liveMu.Unlock()
	sub := NewReplayEpoch()
	s.viewers[peer] = sub
	result := map[string]any{"session_id": key, "stored_session_id": key, "messages": messages, "message_count": len(messages),
		"running": s.cancel != nil, "authority_epoch": a.Epoch, "replay_epoch": a.Instance, "last_sequence": s.sequence,
		"subscription_id": sub, "revision": s.revision, "execution_generation": s.generation,
		"pending": a.pendingReceipts(pending), "prompts": []any{}, "info": info, "open_requests": []any{}}
	if truthy(p["omit_messages"]) {
		result["messages"] = []any{}
		result["messages_omitted"] = true
	}
	return OK(id, result)
}
