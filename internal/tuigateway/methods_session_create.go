package tuigateway

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/connectors"
	"github.com/syntrofic/hermes-agent-go/internal/store"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

// Official session.create / session.resume (methods_session.py) — draft create,
// resume errors, minted-key materialize, and live-unpersisted reattach.

const desktopBackendContract = 8

var mintedSessionKeyRe = regexp.MustCompile(`^\d{8}_\d{6}_[0-9a-f]{6}$`)

type liveSession struct {
	pendingArchive, pendingHidden bool
	AttachedImages                []string // queued local images, guarded by liveMu
	ImageCounter                  int
	RuntimeID                     string
	SessionKey                    string
	Source                        string
	Title                         string
	CWD                           string
	ProfileHome                   string
	desktopTransport              *transport
	CreatedAt                     float64
	History                       []any
	Model                         string
	Hidden                        bool
	Archived                      bool
	Running                       bool // guarded by liveMu
	cancel                        context.CancelFunc
	options                       map[string]any
	authoritative                 bool
	branchNonce, branchParent     string
	branchTime                    time.Time
	Cols                          int
	ToolState                     *tools.SessionState // allocated lazily under liveMu
	transports                    map[*transport]struct{}
	previewBridge                 string
	previewRetryAt                time.Time
	previewReprobe                bool
	tourBridge                    string
}

var (
	liveMu        sync.Mutex
	liveByRuntime = map[string]*liveSession{}
	liveByKey     = map[string]*liveSession{}
)

func resetLiveSessions() {
	liveMu.Lock()
	defer liveMu.Unlock()
	liveByRuntime = map[string]*liveSession{}
	liveByKey = map[string]*liveSession{}
}

func init() {
	Register("session.create", func(c Conn, rid any, params map[string]any) any {
		source := strings.TrimSpace(strOrEmpty(params["source"]))
		if source == "" {
			source = "tui"
		}
		title := strings.TrimSpace(strOrEmpty(params["title"]))
		cwd := resolveCreateCWD(params)
		sid := mintRuntimeID()
		key := mintStoredKey()
		now := float64(time.Now().UnixNano()) / 1e9
		model := strOrEmpty(params["model"])
		if model == "" {
			model = defaultModelName()
		}
		sess := &liveSession{
			RuntimeID:   sid,
			SessionKey:  key,
			Source:      source,
			Title:       title,
			ProfileHome: hermesHomeDir(), options: params,
			CWD:       cwd,
			CreatedAt: now,
			History:   []any{},
			Model:     model,
		}
		liveMu.Lock()
		liveByRuntime[sid] = sess
		liveByKey[key] = sess
		attachSessionTransportLocked(sess, c.transport)
		liveMu.Unlock()
		return OK(rid, map[string]any{
			"session_id":        sid,
			"stored_session_id": key,
			"message_count":     0,
			"messages":          []any{},
			"info":              lazyCreateInfo(cwd, model),
		})
	})

	Register("session.resume", func(c Conn, rid any, params map[string]any) any {
		target := strings.TrimSpace(strOrEmpty(params["session_id"]))
		if target == "" {
			return Err(rid, 4006, "session_id required")
		}
		if live := findLive(target); live != nil {
			liveMu.Lock()
			defer liveMu.Unlock()
			if live.authoritative {
				return Err(rid, 4007, "session not found")
			}
			attachSessionTransportLocked(live, c.transport)
			return OK(rid, resumeLivePayload(live, target))
		}
		live, err := materializeSession(target, params)
		if err != nil {
			return Err(rid, 4007, "session not found")
		}
		liveMu.Lock()
		defer liveMu.Unlock()
		attachSessionTransportLocked(live, c.transport)
		if live.authoritative {
			return Err(rid, 4007, "session not found")
		}
		out := resumeMintedPayload(live, live.SessionKey)
		if truthy(params["omit_messages"]) {
			out["messages"] = []any{}
			out["messages_omitted"] = true
		}
		return OK(rid, out)
	})
}

func findLive(needle string) *liveSession {
	liveMu.Lock()
	defer liveMu.Unlock()
	if s := liveByRuntime[needle]; s != nil {
		return s
	}
	return liveByKey[needle]
}

func attachSessionTransport(session *liveSession, client *transport) {
	liveMu.Lock()
	defer liveMu.Unlock()
	attachSessionTransportLocked(session, client)
}

func attachSessionTransportLocked(session *liveSession, client *transport) {
	if session == nil || client == nil {
		return
	}
	if session.transports == nil {
		session.transports = map[*transport]struct{}{}
	}
	session.transports[client] = struct{}{}
	if session.Source == "desktop" {
		session.desktopTransport = client
	}
}

func mintRuntimeID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func mintStoredKey() string {
	now := time.Now().UTC()
	var b [3]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%s_%s", now.Format("20060102_150405"), hex.EncodeToString(b[:]))
}

func resolveCreateCWD(params map[string]any) string {
	raw := strings.TrimSpace(strOrEmpty(params["cwd"]))
	if raw != "" {
		if st, err := os.Stat(raw); err == nil && st.IsDir() {
			abs, err := filepath.Abs(raw)
			if err == nil {
				return abs
			}
			return raw
		}
		// Desktop arm: keep raw path even when host cannot see it.
		if strings.TrimSpace(strOrEmpty(params["source"])) == "desktop" {
			return raw
		}
	}
	if wd, err := os.Getwd(); err == nil {
		return wd
	}
	return ""
}

func defaultModelName() string {
	// Shape only — oracle scrubs the value. Prefer config when present.
	hh := os.Getenv("HERMES_HOME")
	if hh == "" {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(hh, "config.yaml"))
	if err != nil {
		return ""
	}
	// Minimal parse: model.default: value or model: value
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "default:") {
			return strings.TrimSpace(strings.TrimPrefix(line, "default:"))
		}
	}
	return ""
}

func lazyCreateInfo(cwd, model string) map[string]any {
	return map[string]any{
		"model":            model,
		"tools":            map[string]any{},
		"skills":           map[string]any{},
		"cwd":              cwd,
		"branch":           "",
		"project":          nil,
		"lazy":             true,
		"desktop_contract": desktopBackendContract,
		"profile_name":     "default",
	}
}

func resumeLivePayload(live *liveSession, target string) map[string]any {
	payload := map[string]any{
		"session_id":        live.RuntimeID,
		"stored_session_id": live.SessionKey,
		"message_count":     len(live.History),
		"messages":          live.History,
		"info": map[string]any{
			"model":            live.Model,
			"provider":         "",
			"lazy":             true,
			"desktop_contract": desktopBackendContract,
			"profile_name":     "default",
		},
	}
	if open := OpenServerRequests(live.RuntimeID); len(open) > 0 {
		payload["open_requests"] = open
	}
	if pending := approvalsForSession(live); len(pending) > 0 {
		open, _ := payload["open_requests"].([]any)
		for _, card := range pending {
			open = append(open, map[string]any{
				"id": card.RequestID, "method": "approval", "params": approvalRequestParams(card),
			})
		}
		payload["open_requests"] = open
	}
	if operation := connectors.Current(live.ProfileHome, live.SessionKey); operation != nil {
		payload["pending_connection"] = connectorUIPayload(operation.RequestPayload())
	}
	return payload
}

func resumeMintedPayload(live *liveSession, target string) map[string]any {
	return map[string]any{
		"session_id":       live.RuntimeID,
		"resumed":          target,
		"message_count":    len(live.History),
		"messages":         live.History,
		"messages_omitted": false,
		"info": map[string]any{
			"cwd":              live.CWD,
			"branch":           "",
			"project":          nil,
			"model":            live.Model,
			"tools":            map[string]any{},
			"skills":           map[string]any{},
			"lazy":             true,
			"desktop_contract": desktopBackendContract,
			"profile_name":     "default",
		},
		"inflight":    nil,
		"running":     false,
		"session_key": target,
		"started_at":  live.CreatedAt,
		"status":      "idle",
	}
}

func materializeSession(target string, params map[string]any) (*liveSession, error) {
	db, err := openProfileDB()
	if err != nil {
		return nil, err
	}
	defer db.Close()
	row, found, err := db.ResolveResume(target, "", false, true)
	if err != nil {
		return nil, err
	}
	if !found {
		if !mintedSessionKeyRe.MatchString(target) {
			return nil, sql.ErrNoRows
		}
		source := strings.TrimSpace(strOrEmpty(params["source"]))
		if source == "" {
			source = "tui"
		}
		row, err = db.CreateSession(store.Session{ID: target, Source: source, Model: defaultModelName()})
		if err != nil {
			return nil, err
		}
	}
	if row.CWD == "" || strOrEmpty(params["cwd"]) != "" {
		row.CWD = resolveCreateCWD(params)
	}
	history, err := displayHistory(db, row.ID)
	if err != nil {
		return nil, err
	}
	sess := &liveSession{RuntimeID: mintRuntimeID(), SessionKey: row.ID, Source: row.Source,
		CWD: row.CWD, CreatedAt: row.StartedAt, History: history, Title: row.Title,
		Model: row.Model, ProfileHome: hermesHomeDir(), options: params}
	liveMu.Lock()
	defer liveMu.Unlock()
	if existing := liveByKey[row.ID]; existing != nil {
		return existing, nil
	}
	liveByRuntime[sess.RuntimeID], liveByKey[row.ID] = sess, sess
	return sess, nil
}
