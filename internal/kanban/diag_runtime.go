package kanban

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// DefaultClaimHeartbeatMaxStaleSeconds is official DEFAULT_CLAIM_HEARTBEAT_MAX_STALE_SECONDS.
const DefaultClaimHeartbeatMaxStaleSeconds = 60 * 60

// UnverifiedWorkerFingerprint is official UNVERIFIED_WORKER_FINGERPRINT.
const UnverifiedWorkerFingerprint = "unverified"

// HostPrefix is official _host_prefix: "<hostname>:".
func HostPrefix() string {
	host, err := os.Hostname()
	if err != nil || strings.TrimSpace(host) == "" {
		host = "unknown"
	}
	return host + ":"
}

// RuntimeDiagConfig mirrors official config_from_runtime_config(load_config()).
// Reads fixture $HERMES_HOME/config.yaml merged with defaults — never real ~/.hermes
// unless the process HERMES_HOME points there.
func RuntimeDiagConfig() DiagConfig {
	cfg := DiagConfig{}
	raw, err := config.Load(home.ConfigPath())
	if err != nil || raw == nil {
		return cfg
	}
	return configFromRuntimeMap(raw)
}

func configFromRuntimeMap(raw *pyval.Map) DiagConfig {
	out := DiagConfig{}
	if raw == nil {
		return out
	}
	if kAny, ok := raw.Get("kanban"); ok {
		if km, ok := kAny.(*pyval.Map); ok {
			kanban := mapFromPy(km)
			for k, v := range configFromKanbanMap(kanban) {
				out[k] = v
			}
			out["kanban"] = kanban
		}
	}
	for _, key := range []string{"auxiliary", "model"} {
		if v, ok := raw.Get(key); ok && v != nil {
			out[key] = pyToPlain(v)
		}
	}
	return out
}

func configFromKanbanMap(kanban map[string]any) DiagConfig {
	out := DiagConfig{}
	if kanban == nil {
		kanban = map[string]any{}
	}
	diagCfg := map[string]any{}
	if d, ok := kanban["diagnostics"].(map[string]any); ok {
		for k, v := range d {
			diagCfg[k] = v
		}
	}
	failLimit := kanban["failure_limit"]
	if failLimit == nil {
		failLimit = DefaultDiagConfig()["failure_threshold"]
	}
	if _, ok := diagCfg["failure_limit"]; !ok {
		diagCfg["failure_limit"] = failLimit
	}
	if _, ok := diagCfg["failure_threshold"]; !ok {
		if _, ok2 := diagCfg["spawn_failure_threshold"]; !ok2 {
			diagCfg["failure_threshold"] = diagCfg["failure_limit"]
		}
	}
	for k, v := range diagCfg {
		out[k] = v
	}
	return out
}

func mapFromPy(m *pyval.Map) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(m.Keys))
	for _, k := range m.Keys {
		out[k] = pyToPlain(m.M[k])
	}
	return out
}

func pyToPlain(v any) any {
	switch x := v.(type) {
	case *pyval.Map:
		return mapFromPy(x)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = pyToPlain(e)
		}
		return out
	default:
		return x
	}
}

func pidAlive(pid int64) bool {
	if pid <= 0 {
		return false
	}
	// POSIX existence probe (Linux box). Zombie → dead via /proc status.
	if err := syscall.Kill(int(pid), 0); err != nil {
		return false
	}
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		// proc gone after kill(0) race → dead
		if os.IsNotExist(err) {
			return false
		}
		return true
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "State:") {
			rest := strings.TrimSpace(strings.TrimPrefix(line, "State:"))
			if strings.Contains(rest, "Z") {
				return false
			}
			break
		}
	}
	return true
}

func workerAlive(pid any, startedAt any) bool {
	p := asInt64(pid)
	if p == nil || *p <= 0 {
		return false
	}
	if !pidAlive(*p) {
		return false
	}
	if startedAt == nil {
		return true // legacy row: existence answer
	}
	if s, ok := startedAt.(string); ok && s == UnverifiedWorkerFingerprint {
		return true
	}
	// Fingerprint match leftover for `|` boot-witness rows: if we cannot verify,
	// treat as recycled (not our worker) so we do not suppress stale_running.
	if s, ok := startedAt.(string); ok && strings.Contains(s, "|") {
		return false
	}
	// Integer start-time fingerprints: without process start-time probe, do not
	// claim the live pid is ours (same fail-closed posture as unverifiable `|` rows).
	if _, ok := startedAt.(int64); ok {
		return false
	}
	if _, ok := startedAt.(int); ok {
		return false
	}
	return true
}

func asInt64(v any) *int64 {
	switch x := v.(type) {
	case nil:
		return nil
	case int64:
		v := x
		return &v
	case int:
		v := int64(x)
		return &v
	case float64:
		v := int64(x)
		return &v
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		if err != nil {
			return nil
		}
		return &n
	case *int64:
		return x
	default:
		return nil
	}
}
