package cli

import (
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/browser"
)

func remoteBrowserGateway() bool {
	raw := strings.TrimSpace(os.Getenv("HERMES_TUI_GATEWAY_URL"))
	if raw == "" {
		return false
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return true
	}
	host := strings.ToLower(strings.Trim(parsed.Hostname(), "[]"))
	return host != "" && host != "127.0.0.1" && host != "localhost" && host != "::1"
}

func normalizeBrowserSlashURL(raw string) (string, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = browser.DefaultCDPURL
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Hostname() == "" {
		return "", "missing host in browser url: " + browser.RedactURL(raw)
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https", "ws", "wss":
	default:
		return "", "unsupported browser url: " + browser.RedactURL(raw)
	}
	if strings.HasPrefix(parsed.Path, "/devtools/browser/") {
		return parsed.String(), ""
	}
	parsed.Path, parsed.RawPath, parsed.RawQuery, parsed.Fragment = "", "", "", ""
	return parsed.String(), ""
}

func browserSlashBlock(lines ...string) string {
	return "\n" + strings.Join(lines, "\n") + "\n\n"
}

// slashBrowser uses the gateway's browser.manage method so the endpoint is
// published in the process that actually runs the agent's browser tools.
func slashBrowser(c *Ctx, action, target string) string {
	if (action == "connect" || action == "disconnect") && remoteBrowserGateway() {
		return browserSlashBlock("/browser connect and /browser disconnect manage a Chromium-family browser on the gateway host — only available when connected to a local gateway.")
	}
	params := map[string]any{"action": action}
	if nsString(c.Args, "session") != "" {
		params["session_id"] = nsString(c.Args, "session")
	}
	if action == "connect" {
		normalized, problem := normalizeBrowserSlashURL(target)
		if problem != "" {
			return browserSlashBlock(problem)
		}
		params["url"] = normalized
	}
	gateway, err := connectSessionGateway(8 << 20)
	if err != nil {
		return browserSlashBlock("⚠ " + err.Error())
	}
	defer gateway.socket.CloseNow()
	result, err := gateway.call("browser.manage", params)
	if err != nil {
		return browserSlashBlock("⚠ " + err.Error())
	}
	var lines []string
	if messages, ok := result["messages"].([]any); ok {
		for _, message := range messages {
			lines = append(lines, fmt.Sprint(message))
		}
	}
	connected, _ := result["connected"].(bool)
	endpoint, _ := result["url"].(string)
	switch action {
	case "connect":
		if !connected {
			lines = append(lines, "Browser not connected — start a Chromium-family browser with remote debugging and retry /browser connect")
		} else {
			lines = append(lines, "🌐 Browser connected to live Chromium-family browser via CDP")
			if endpoint != "" {
				lines = append(lines, "   Endpoint: "+endpoint)
			}
		}
	case "disconnect":
		lines = append(lines, "🌐 Browser disconnected from live Chromium-family browser", "Browser tools reverted to default mode (local headless or cloud provider)")
	default:
		if connected {
			lines = append(lines, "🌐 Browser: connected to live Chromium-family browser via CDP")
			if endpoint != "" {
				lines = append(lines, "   Endpoint: "+endpoint)
			}
		} else {
			lines = append(lines, "🌐 Browser: the gateway's default browser backend (no live CDP connection)")
		}
		lines = append(lines, "/browser connect      — connect to your live Chromium-family browser", "/browser disconnect   — revert to default")
	}
	return browserSlashBlock(lines...)
}
