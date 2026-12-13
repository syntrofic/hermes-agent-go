package tuigateway

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/browser"
)

func init() {
	Register("browser.manage", browserManage)
}

func browserManage(c Conn, rid any, params map[string]any) any {
	action := strings.ToLower(strings.TrimSpace(strOrEmpty(params["action"])))
	profile := hermesHomeDir()
	if c.Authority != nil {
		profile = c.Authority.Profile
	} else if session := findLive(strOrEmpty(params["session_id"])); session != nil {
		if session.ProfileHome != "" {
			profile = session.ProfileHome
		}
	} else if name := strings.TrimSpace(strOrEmpty(params["profile"])); name != "" && name != "default" && name != "current" {
		return Err(rid, 4064, fmt.Sprintf("Profile '%s' does not exist.", name))
	}
	manager := browser.DefaultManager
	sid := strOrEmpty(params["session_id"])
	messages := []string{}
	announce := func(message, level string) {
		messages = append(messages, message)
		if sid != "" && c.transport != nil && c.transport.peer != nil {
			_ = c.transport.peer.send(map[string]any{"jsonrpc": "2.0", "method": "event", "params": map[string]any{
				"session_id": sid, "type": "browser.progress", "payload": map[string]any{"message": message, "level": level},
			}})
		}
	}
	switch action {
	case "status":
		raw := manager.Raw(profile)
		return OK(rid, map[string]any{"connected": raw != "", "url": browser.RedactURL(raw)})
	case "disconnect":
		manager.StopHome(profile)
		manager.ClearLive(profile)
		return OK(rid, map[string]any{"connected": false})
	case "connect":
		if raw, exists := params["url"]; exists && raw != nil {
			if _, ok := raw.(string); !ok {
				return Err(rid, 4015, "browser url must be a string")
			}
		}
		raw := strings.TrimSpace(strOrEmpty(params["url"]))
		if raw == "" {
			raw = browser.DefaultCDPURL
		}
		if !strings.Contains(raw, "://") {
			raw = "http://" + raw
		}
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Hostname() == "" {
			return Err(rid, 4015, "missing host in browser url: "+browser.RedactURL(raw))
		}
		switch strings.ToLower(parsed.Scheme) {
		case "http", "https", "ws", "wss":
		default:
			return Err(rid, 4015, "unsupported browser url: "+browser.RedactURL(raw))
		}
		if parsed.Port() == "" {
			port := "80"
			if parsed.Scheme == "https" || parsed.Scheme == "wss" {
				port = "443"
			}
			parsed.Host = parsed.Hostname() + ":" + port
		}
		if isDefaultLocalCDP(parsed) {
			raw = browser.DefaultCDPURL
			parsed, _ = url.Parse(raw)
		}
		ctx := context.Background()
		if c.transport != nil {
			ctx = c.transport.ctx
		}
		if (parsed.Scheme == "ws" || parsed.Scheme == "wss") && strings.HasPrefix(parsed.Path, "/devtools/browser/") {
			if !browser.Reachable(ctx, raw, 2*time.Second) {
				return Err(rid, 5031, "could not reach browser CDP at "+browser.RedactURL(raw))
			}
		} else if isDefaultLocalCDP(parsed) {
			discovered, err := browser.ConnectLocal(ctx, profile, announce)
			if err != nil {
				announce(err.Error(), "error")
				return OK(rid, map[string]any{"connected": false, "url": raw, "messages": messages})
			}
			raw = discovered
			parsed, _ = url.Parse(raw)
		} else if !browser.Reachable(ctx, raw, 2*time.Second) {
			return Err(rid, 5031, "could not reach browser CDP at "+browser.RedactURL(raw))
		}
		if strings.HasPrefix(parsed.Path, "/devtools/browser/") {
			raw = parsed.String()
		} else {
			parsed.Path, parsed.RawPath, parsed.RawQuery, parsed.Fragment = "", "", "", ""
			raw = parsed.String()
		}
		manager.StopHome(profile)
		manager.SetLive(profile, raw)
		result := map[string]any{"connected": true, "url": browser.RedactURL(raw)}
		if len(messages) > 0 {
			result["messages"] = messages
		}
		return OK(rid, result)
	default:
		return Err(rid, 4015, "unknown browser action: "+action)
	}
}

func isDefaultLocalCDP(parsed *url.URL) bool {
	if parsed == nil || parsed.Scheme != "http" && parsed.Scheme != "ws" {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	port := parsed.Port()
	if port == "" {
		port = "80"
	}
	return (host == "127.0.0.1" || host == "localhost" || host == "::1") && port == "9222" &&
		(parsed.Path == "" || parsed.Path == "/" || parsed.Path == "/json" || parsed.Path == "/json/version")
}

func browserSlash(c Conn, id any, s liveSession, arg string, viaSlash bool) any {
	fields := strings.Fields(strings.TrimSpace(arg))
	action := "status"
	if len(fields) > 0 {
		action = strings.ToLower(fields[0])
	}
	if action == "use" {
		return commandOutput(id, "\nUsage: /browser connect|disconnect|status\n", viaSlash)
	}
	if action != "status" && action != "connect" && action != "disconnect" {
		return commandOutput(id, "\nUsage: /browser connect|disconnect|status\n", viaSlash)
	}
	params := map[string]any{"action": action, "session_id": s.RuntimeID}
	if action == "connect" && len(fields) > 1 {
		params["url"] = fields[1]
	}
	return browserManage(c, id, params)
}
