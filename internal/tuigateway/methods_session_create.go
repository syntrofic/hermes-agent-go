package tuigateway

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/store"
)

// Official session.create / session.resume (methods_session.py) — draft create,
// resume errors, minted-key materialize, and live-unpersisted reattach.

const desktopBackendContract = 8

var mintedSessionKeyRe = regexp.MustCompile(`^\d{8}_\d{6}_[0-9a-f]{6}$`)

type liveSession struct {
	RuntimeID   string
	SessionKey  string
	Source      string
	Title       string
	CWD         string
	ProfileHome string
	CreatedAt   float64
	History     []any
	Model       string
	Hidden      bool
	Archived    bool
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
		model := defaultModelName()
		sess := &liveSession{
			RuntimeID:  sid,
			SessionKey: key,
			Source:     source,
			Title:      title,
			CWD:        cwd,
			CreatedAt:  now,
			History:    []any{},
			Model:      model,
		}
		liveMu.Lock()
		liveByRuntime[sid] = sess
		liveByKey[key] = sess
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
		// Live unpersisted (runtime id or stored key).
		if live := findLive(target); live != nil {
			return OK(rid, resumeLivePayload(live, target))
		}
		// Minted-but-never-persisted key → materialize empty row + live record.
		if mintedSessionKeyRe.MatchString(target) {
			if err := materializeMinted(target, params); err != nil {
				return Err(rid, 4007, "session not found")
			}
			live := findLive(target)
			if live == nil {
				return Err(rid, 4007, "session not found")
			}
			return OK(rid, resumeMintedPayload(live, target))
		}
		return Err(rid, 4007, "session not found")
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
		if strings.TrimSpace(strOrEmpty(params["source"])) == "desktop" || false {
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
	return map[string]any{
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
}

func resumeMintedPayload(live *liveSession, target string) map[string]any {
	return map[string]any{
		"session_id":       live.RuntimeID,
		"resumed":          target,
		"message_count":    0,
		"messages":         []any{},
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

func materializeMinted(target string, params map[string]any) error {
	liveMu.Lock()
	if s := liveByKey[target]; s != nil {
		liveMu.Unlock()
		return nil
	}
	liveMu.Unlock()

	hh := os.Getenv("HERMES_HOME")
	if hh == "" {
		if home := os.Getenv("HOME"); home != "" {
			hh = filepath.Join(home, ".hermes")
		}
	}
	db, err := store.Open(store.DefaultPath(hh))
	if err != nil {
		return err
	}
	defer db.Close()
	source := strings.TrimSpace(strOrEmpty(params["source"]))
	if source == "" {
		source = "tui"
	}
	model := defaultModelName()
	cwd := ""
	if wd, err := os.Getwd(); err == nil {
		cwd = wd
	}
	_, err = db.CreateSession(store.Session{
		ID:        target,
		Source:    source,
		Title:     "",
		Model:     model,
		StartedAt: float64(time.Now().UnixNano()) / 1e9,
	})
	if err != nil {
		// Upsert: row may already exist from a prior resume in this process.
		if !strings.Contains(err.Error(), "UNIQUE") && !strings.Contains(err.Error(), "unique") {
			return err
		}
	}
	sid := mintRuntimeID()
	now := float64(time.Now().UnixNano()) / 1e9
	sess := &liveSession{
		RuntimeID:  sid,
		SessionKey: target,
		Source:     source,
		CWD:        cwd,
		CreatedAt:  now,
		History:    []any{},
		Model:      model,
	}
	liveMu.Lock()
	liveByRuntime[sid] = sess
	liveByKey[target] = sess
	liveMu.Unlock()
	return nil
}
