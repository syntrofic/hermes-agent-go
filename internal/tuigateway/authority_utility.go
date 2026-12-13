package tuigateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/store"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

// ownerUtility keeps canonical utility methods on the authority path. The
// legacy handlers intentionally retain their standalone contracts.
func (c Conn) ownerUtility(method string, id any, p map[string]any) (any, bool) {
	a := c.Authority
	a.mu.Lock()
	closed := a.closing || a.ctx.Err() != nil
	a.mu.Unlock()
	if closed {
		return refused(id, "gateway_draining", ""), true
	}
	key := strOrEmpty(p["session_id"])
	if key != "" {
		a.mu.Lock()
		a.mu.Unlock()
	}
	switch method {
	case "config.get":
		if key != "" {
			if response, ok := c.ownerSessionRead(id, key, p); !ok {
				return response, true
			}
		}
		handler, ok := Lookup(method)
		if !ok {
			return nil, false
		}
		return handler(c, id, p), true
	case "config.set":
		if _, model := p["key"].(string); model && p["key"] == "model" {
			return refused(id, "use_session_mutation_model", "key"), true
		}
		if key != "" {
			if response, ok := c.ownerSessionControl(id, key, p); !ok {
				return response, true
			}
		}
		return c.ownerConfigSet(id, p), true
	case "clarify.lock":
		return c.ownerClarifyLock(id, p), true
	case "profiles.list":
		return c.ownerProfilesList(id, p), true
	case "session.list":
		return c.ownerSessionList(id, p), true
	case "shell.exec":
		return c.ownerShellExec(id, key, p), true
	}
	return nil, false
}

func (c Conn) ownerSessionRead(id any, key string, p map[string]any) (any, bool) {
	a := c.Authority
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closing || a.ctx.Err() != nil {
		return refused(id, "gateway_draining", ""), true
	}
	s := a.sessions[key]
	if s == nil {
		return refused(id, "not_found", "session_id"), true
	}
	if _, attached := s.viewers[c.peer]; !attached {
		return refused(id, "not_attached", "session_id"), true
	}
	return nil, false
}

func (c Conn) ownerSessionControl(id any, key string, p map[string]any) (any, bool) {
	if response, denied := c.ownerSessionRead(id, key, p); denied {
		return response, true
	}
	return nil, false
}

func ownerStringParam(id any, p map[string]any, key string, required bool) (string, any) {
	raw, exists := p[key]
	if !exists && !required {
		return "", nil
	}
	value, ok := raw.(string)
	if !ok || required && strings.TrimSpace(value) == "" {
		return "", refused(id, "invalid_params", key)
	}
	return value, nil
}

func (c Conn) ownerConfigSet(id any, p map[string]any) any {
	key, response := ownerStringParam(id, p, "key", true)
	if response != nil {
		return response
	}
	if scope, response := ownerStringParam(id, p, "scope", false); response != nil {
		return response
	} else if scope != "" && scope != "session" && scope != "global" {
		return refused(id, "invalid_params", "scope")
	}
	if raw, exists := p["confirm_expensive_model"]; exists {
		if _, ok := raw.(bool); !ok {
			return refused(id, "invalid_params", "confirm_expensive_model")
		}
	}
	path := filepath.Join(c.Authority.Profile, "config.yaml")
	switch key {
	case "busy", "approvals.mode", "approval_mode", "details_mode", "thinking_mode", "theme", "indicator", "voice.voice_chat_mode", "density", "battery", "timestamps", "statusbar", "mouse":
	default:
		return refused(id, "invalid_params", "key")
	}
	lockConfigWrite(path)
	defer unlockConfigWrite()
	cfg, err := config.LoadForProfileEdit(path)
	if err != nil {
		return refused(id, "storage_unavailable", "config")
	}
	edits, err := ownerConfigEdits(cfg, key, p["value"])
	if err != nil {
		return refused(id, "invalid_params", "value")
	}
	if err := config.WriteConfigKeys(path, edits...); err != nil {
		return refused(id, "storage_unavailable", "config")
	}
	return OK(id, map[string]any{"key": key, "value": ownerConfigResultValue(cfg, key)})
}

var ownerConfigWriteMu = struct {
	sync.Mutex
}{}

func lockConfigWrite(string) { ownerConfigWriteMu.Lock() }
func unlockConfigWrite()     { ownerConfigWriteMu.Unlock() }

func ownerConfigEdits(cfg *configMap, key string, value any) ([]config.KV, error) {
	word := configSetWord(value)
	result := map[string]struct {
		field   string
		allowed map[string]struct{}
	}{
		"busy":                  {"display.busy_input_mode", busyModes},
		"approvals.mode":        {"approvals.mode", approvalModes},
		"approval_mode":         {"approvals.mode", approvalModes},
		"details_mode":          {"display.details_mode", detailModes},
		"thinking_mode":         {"display.thinking_mode", thinkingModes},
		"theme":                 {"display.tui_theme", themeModes},
		"indicator":             {"display.tui_status_indicator", indicatorStyles},
		"voice.voice_chat_mode": {"voice.voice_chat_mode", map[string]struct{}{"chained": {}, "gpt-live": {}}},
	}
	if spec, ok := result[key]; ok {
		if _, ok := spec.allowed[word]; !ok {
			return nil, errors.New("invalid value")
		}
		edits := []config.KV{{Key: spec.field, Value: word}}
		if key == "thinking_mode" {
			mode := "collapsed"
			if word == "full" {
				mode = "expanded"
			}
			edits = append(edits, config.KV{Key: "display.details_mode", Value: mode})
		}
		return edits, nil
	}
	display := mapSection(cfg, "display")
	switch key {
	case "density", "battery", "timestamps":
		fields := map[string]string{"density": "display.tui_compact", "battery": "display.battery", "timestamps": "display.timestamps"}
		parsed, ok := ownerBoolWord(value)
		if ok != nil {
			return nil, errors.New("invalid value")
		}
		return []config.KV{{Key: fields[key], Value: parsed}}, nil
	case "statusbar":
		normalized, err := ownerToggleWord(word, coerceStatusbar(display["tui_statusbar"]), statusbarModes)
		if err != nil {
			return nil, err
		}
		return []config.KV{{Key: "display.tui_statusbar", Value: normalized}}, nil
	case "mouse":
		normalized, err := ownerToggleWord(configSetRawWord(value), displayMouseTracking(display), nil)
		if err != nil {
			return nil, err
		}
		mapped, ok := mouseAliases[normalized]
		if !ok {
			return nil, errors.New("invalid value")
		}
		return []config.KV{{Key: "display.mouse_tracking", Value: mapped}}, nil
	}
	return nil, errors.New("invalid key")
}

func ownerBoolWord(value any) (bool, error) {
	if value, ok := value.(bool); ok {
		return value, nil
	}
	switch configSetWord(value) {
	case "", "toggle":
		return false, errors.New("toggle needs current display")
	case "on", "true", "yes":
		return true, nil
	case "off", "false", "no":
		return false, nil
	}
	return false, errors.New("invalid boolean")
}

func ownerToggleWord(word, current string, allowed map[string]struct{}) (string, error) {
	if word == "" || word == "toggle" {
		if current == "off" {
			current = "top"
		} else {
			current = "off"
		}
		return current, nil
	}
	if word == "on" {
		return "top", nil
	}
	if allowed != nil {
		if _, ok := allowed[word]; !ok {
			return "", errors.New("invalid value")
		}
		return word, nil
	}
	if _, ok := mouseAliases[word]; !ok {
		return "", errors.New("invalid value")
	}
	return word, nil
}

func ownerConfigResultValue(cfg *configMap, key string) any {
	display := mapSection(cfg, key)
	_ = display
	return configSetWord(cfg.M[key])
}

// configMap aliases the loaded configuration without exporting pyval details.
type configMap = pyval.Map

func (c Conn) ownerClarifyLock(id any, p map[string]any) any {
	requestID, response := ownerStringParam(id, p, "request_id", true)
	if response != nil {
		return response
	}
	questionID, response := ownerStringParam(id, p, "question_id", true)
	if response != nil {
		return response
	}
	var answer any = ""
	if raw, exists := p["answer"]; exists {
		answer = raw
		if answer != nil {
			if text, ok := answer.(string); ok {
				answer = text
			} else {
				encoded, _ := json.Marshal(answer)
				answer = string(encoded)
			}
		}
	}
	remaining, err := LockAnswer(requestID, questionID, answer)
	if err != nil {
		return refused(id, "invalid_params", "question_id")
	}
	if remaining == nil {
		return OK(id, map[string]any{"status": "expired"})
	}
	return OK(id, map[string]any{"status": "ok", "remaining": remaining})
}

func (c Conn) ownerProfilesList(id any, p map[string]any) any {
	include := TruthyDefault(p["include_sessions"], true)
	if raw, exists := p["include_sessions"]; exists {
		if _, ok := raw.(bool); !ok {
			return refused(id, "invalid_params", "include_sessions")
		}
	}
	root := home.RootForEnvHome(c.Authority.Profile, c.Authority.Profile)
	rows := []any{profileRosterRow("default", root, include)}
	entries, _ := os.ReadDir(filepath.Join(root, "profiles"))
	for _, entry := range entries {
		path := filepath.Join(root, "profiles", entry.Name())
		if entry.IsDir() && home.ProfileIDRe.MatchString(entry.Name()) && entry.Name() != "default" && home.NamedProfileIsLive(path) {
			rows = append(rows, profileRosterRow(entry.Name(), path, false))
		}
	}
	return OK(id, map[string]any{"profiles": rows, "bot_mode_protocol": true, "install_id": readOrCreateInstallID(root)})
}

func (c Conn) ownerSessionList(id any, p map[string]any) any {
	limit := 200
	if raw, exists := p["limit"]; exists {
		value, ok := raw.(json.Number)
		if !ok {
			return refused(id, "invalid_params", "limit")
		}
		parsed, err := value.Int64()
		if err != nil || parsed < 1 || parsed > 200 {
			return refused(id, "invalid_params", "limit")
		}
		limit = int(parsed)
	}
	for _, field := range []string{"scope", "workspace", "query", "cursor", "title"} {
		if _, response := ownerStringParam(id, p, field, false); response != nil {
			return response
		}
	}
	for _, field := range []string{"include_hidden", "picker"} {
		if raw, exists := p[field]; exists {
			if _, ok := raw.(bool); !ok {
				return refused(id, "invalid_params", field)
			}
		}
	}
	scope := strOrEmpty(p["scope"])
	if scope == "" {
		scope = "live"
	}
	if scope != "live" && scope != "stored" {
		return refused(id, "invalid_params", "scope")
	}
	if strOrEmpty(p["title"]) != "" && (scope != "live" || p["picker"] == true || strOrEmpty(p["workspace"]) != "") {
		return refused(id, "invalid_params", "title")
	}
	db, err := store.OpenReadOnly(store.DefaultPath(c.Authority.Profile))
	if err != nil {
		return refused(id, "storage_unavailable", "")
	}
	defer db.Close()
	if scope == "stored" {
		rows, err := listSessions(db, limit, truthy(p["include_hidden"]))
		if err != nil {
			return refused(id, "storage_unavailable", "")
		}
		return OK(id, map[string]any{"sessions": rows, "scope": "stored"})
	}
	c.Authority.mu.Lock()
	keys := make([]string, 0, len(c.Authority.sessions))
	for key := range c.Authority.sessions {
		keys = append(keys, key)
	}
	c.Authority.mu.Unlock()
	rows := []any{}
	for _, key := range keys {
		row, found, err := db.LookupSession(key)
		if err != nil {
			return refused(id, "storage_unavailable", "")
		}
		if !found || deniedSource(row.Source) {
			continue
		}
		if !truthy(p["include_hidden"]) {
			var hidden, archived int
			if err := db.SQL.QueryRow(`SELECT coalesce(hidden,0),coalesce(archived,0) FROM sessions WHERE id=?`, key).Scan(&hidden, &archived); err != nil {
				return refused(id, "storage_unavailable", "")
			}
			if hidden != 0 || archived != 0 {
				continue
			}
		}
		item := sessionSummary(key, row.Title, row.Source, row.StartedAt, row.MessageCount)
		item["session_id"], item["running"] = key, row.Source != ""
		rows = append(rows, item)
		if len(rows) == limit {
			break
		}
	}
	return OK(id, map[string]any{"sessions": rows, "scope": "live"})
}

func (c Conn) ownerShellExec(id any, key string, p map[string]any) any {
	command, response := ownerStringParam(id, p, "command", true)
	if response != nil {
		return response
	}
	if strings.TrimSpace(command) == "" {
		return refused(id, "invalid_params", "command")
	}
	if hardline, dangerous, _ := tools.DetectShellCommand(command); hardline || dangerous {
		return refused(id, "dangerous_command", "command")
	}
	c.Authority.mu.Lock()
	s := c.Authority.sessions[key]
	if s == nil {
		c.Authority.mu.Unlock()
		return refused(id, "not_found", "session_id")
	}
	_, attached := s.viewers[c.peer]
	cwd, profile := s.live.CWD, c.Authority.Profile
	c.Authority.mu.Unlock()
	if !attached {
		return refused(id, "not_attached", "session_id")
	}
	if info, err := os.Stat(cwd); err != nil || !info.IsDir() {
		return refused(id, "cwd_unavailable", "session_id")
	}
	host := proc.DefaultHost
	host.Getenv = func(name string) string {
		if name == "HERMES_HOME" {
			return profile
		}
		return os.Getenv(name)
	}
	env := host.ScrubEnv(host.Environ(), map[string]string{"HERMES_HOME": profile})
	ctx := context.Background()
	if c.transport != nil {
		ctx = c.transport.ctx
	}
	result := proc.Run(ctx, proc.Cmd{Argv: []string{"/bin/sh", "-c", command}, Dir: cwd, Env: proc.EnvList(env), Timeout: 30 * time.Second, Grace: time.Second, Drain: time.Second, MaxOutput: 1 << 20})
	if result.TimedOut {
		return refused(id, "command_timeout", "")
	}
	if result.Err != nil {
		return refused(id, "command_failed", "")
	}
	return OK(id, map[string]any{"stdout": shellRPCTail(string(result.Stdout), 4000), "stderr": shellRPCTail(string(result.Stderr), 2000), "code": result.ExitCode})
}

var _ = dotenv.Parse
var _ = fmt.Sprint
