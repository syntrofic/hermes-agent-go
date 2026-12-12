package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

// The epoch includes PID 1's Linux start ticks, so restarting a container
// invalidates an old marker even when the boot ID and profile volume survive.
func dashboardDrainEpoch() string {
	if runtime.GOOS != "linux" {
		return ""
	}
	b, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	boot := strings.TrimSpace(string(b))
	start := ""
	if ticks, err := proc.ProcessStartTime(1); err == nil {
		start = strconv.FormatUint(ticks, 10)
	}
	if boot == "" && start == "" {
		return ""
	}
	return boot + ":" + start
}

func (s *Server) gatewayDrain(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	var body map[string]any
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil || len(bytes.TrimSpace(data)) != 0 && json.Unmarshal(data, &body) != nil {
		writeJSON(w, 400, map[string]string{"detail": "Invalid drain request"})
		return
	}
	action := "drain"
	if x, ok := body["action"]; ok {
		action = strings.ToLower(strings.TrimSpace(fmt.Sprint(x)))
	}
	if action != "drain" && action != "cancel" {
		writeJSON(w, 400, map[string]string{"detail": fmt.Sprintf("Unknown drain action '%s'; expected 'drain' or 'cancel'", action)})
		return
	}
	path := filepath.Join(home.Dir(), ".drain_request.json")
	s.gatewayActions.mu.Lock()
	defer s.gatewayActions.mu.Unlock()
	if !dashboardFileAllowed(path) {
		configWriteFailure(w)
		return
	}
	if action == "cancel" {
		err := os.Remove(path)
		if err != nil && !os.IsNotExist(err) {
			configWriteFailure(w)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "action": action, "was_draining": err == nil})
		return
	}
	suppress, _ := body["suppress_notification"].(bool)
	at := time.Now().UTC().Format("2006-01-02T15:04:05.000000+00:00")
	payload := map[string]any{"action": action, "principal": "dashboard", "epoch": dashboardDrainEpoch(), "requested_at": at, "suppress_notification": suppress}
	b, _ := json.Marshal(payload)
	if err := config.WriteUserConfig(path, b); err != nil {
		configWriteFailure(w)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "action": action, "draining": true, "requested_at": at, "suppress_notification": suppress})
}
