package gateway

import (
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"
)

// DeepChecks is opt-in. A normal or --full status stays offline.
func DeepChecks(modelsURL string, portProbe func() bool) string {
	var lines strings.Builder
	lines.WriteString(section("Deep Checks"))
	if key := firstEnv("OPENROUTER_API_KEY"); key != "" {
		req, err := http.NewRequest(http.MethodGet, modelsURL, nil)
		if err == nil {
			req.Header.Set("Authorization", "Bearer "+key)
			client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			resp, e := client.Do(req)
			if e == nil {
				resp.Body.Close()
				lines.WriteString(kvFlag("OpenRouter:", resp.StatusCode == 200, "reachable", fmt.Sprintf("error (%d)", resp.StatusCode)) + "\n")
			} else {
				lines.WriteString(kv("OpenRouter:", "✗ error: request failed") + "\n")
			}
		}
	}
	state := "available"
	if portProbe() {
		state = "in use"
	}
	lines.WriteString(kv("Port 18789:", state) + "\n")
	return lines.String()
}

func GatewayPortUsed() bool {
	conn, err := net.DialTimeout("tcp4", "127.0.0.1:18789", time.Second)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}
