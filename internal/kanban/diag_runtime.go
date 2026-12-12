package kanban

import (
	"fmt"
	"math"
	"os"
	"runtime"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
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
	if pid <= 0 || pid > 1<<31-1 {
		return false
	}
	return proc.PidExists(int(pid)) && !proc.IsZombie(int(pid))
}

// The start ticks in Linux /proc are relative to boot. Match the Python
// boot ID and PID 1 witness so a persisted claim cannot match a recycled PID.
func processFingerprint(pid int) string {
	if pid <= 0 {
		return ""
	}
	start, err := proc.ProcessStartTime(pid)
	if err != nil || start == 0 {
		return ""
	}
	epoch := ""
	if runtime.GOOS == "linux" {
		b, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
		bootID := strings.TrimSpace(string(b))
		initStart := ""
		if n, err := proc.ProcessStartTime(1); err == nil {
			initStart = strconv.FormatUint(n, 10)
		}
		if bootID != "" || initStart != "" {
			epoch = bootID + ":" + initStart
		}
	}
	return epoch + "|" + strconv.FormatUint(start, 10)
}

func workerAlive(pid any, startedAt any) bool {
	p := asInt64(pid)
	if p == nil || !pidAlive(*p) {
		return false
	}
	if startedAt == nil || startedAt == UnverifiedWorkerFingerprint {
		return true
	}
	if raw, ok := startedAt.(string); ok && strings.Contains(raw, "|") {
		return raw == processFingerprint(int(*p))
	}
	// Older rows only carry the start time. Reject unreadable or invalid values.
	current, err := proc.ProcessStartTime(int(*p))
	if err != nil || current == 0 {
		return false
	}
	recorded, err := strconv.ParseFloat(strings.TrimSpace(fmt.Sprint(startedAt)), 64)
	return err == nil && recorded > 0 && math.Abs(float64(current)-recorded) <= .001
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
