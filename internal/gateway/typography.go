package gateway

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

const (
	statusHeaderTop = "┌─────────────────────────────────────────────────────────┐"
	statusHeaderMid = "│                 ☤ Hermes Agent Status                  │"
	statusHeaderBot = "└─────────────────────────────────────────────────────────┘"
)

var statusRunningHints = map[string][]string{
	"termux": {"Termux note:", "  Android may stop background jobs when Termux is suspended"},
	"wsl": {
		"WSL note:", "  The gateway is running in foreground/manual mode (recommended for WSL).",
		"  Use tmux or screen for persistence across terminal closes.",
	},
	"windows": {"To install as a Windows Scheduled Task (auto-start on login):", "  hermes gateway install"},
	"other": {
		"To install as a service:", "  hermes gateway install", "  sudo hermes gateway install --system",
	},
}

var statusStoppedHints = map[string][]string{
	"termux": {
		"  nohup hermes gateway run > ~/.hermes/logs/gateway.log 2>&1 &  # Best-effort background start",
	},
	"wsl": {
		"  tmux new -s hermes 'hermes gateway run'         # persistent via tmux",
		"  nohup hermes gateway run > ~/.hermes/logs/gateway.log 2>&1 &  # background",
	},
	"windows": {"  hermes gateway install  # Install as Windows Scheduled Task (auto-start on login)"},
	"other": {
		"  hermes gateway install  # Install as user service",
		"  sudo hermes gateway install --system  # Install as boot-time system service",
	},
}

// HostKind is official _status_host_kind: termux, wsl, windows, or other.
func HostKind() string {
	if os.Getenv("PREFIX") != "" && strings.Contains(os.Getenv("PREFIX"), "com.termux") {
		return "termux"
	}
	if _, err := os.Stat("/etc/wsl.conf"); err == nil {
		return "wsl"
	}
	if raw, err := os.ReadFile("/proc/version"); err == nil && strings.Contains(strings.ToLower(string(raw)), "microsoft") {
		return "wsl"
	}
	if os.Getenv("WSL_DISTRO_NAME") != "" || os.Getenv("WSL_INTEROP") != "" {
		return "wsl"
	}
	return "other"
}

func checkMark(ok bool) string {
	if ok {
		return "✓"
	}
	return "✗"
}

func kv(label, value string) string {
	return fmt.Sprintf("  %-14s%s", label, value)
}

func kvFlag(label string, ok bool, on, off string) string {
	text := off
	if ok {
		text = on
	}
	return kv(label, checkMark(ok)+" "+text)
}

// FormatGatewayStatus is official hermes gateway status typography for the
// no-installed-service path (manual / not running). systemd/launchd unit
// typography, multiplexer, and journalctl --deep are leftovers.
func FormatGatewayStatus(snap Snapshot, hostKind string, other []Profile) string {
	if hostKind == "" {
		hostKind = HostKind()
	}
	hints, ok := statusStoppedHints[hostKind]
	if !ok {
		hints = statusStoppedHints["other"]
	}
	runHints, ok := statusRunningHints[hostKind]
	if !ok {
		runHints = statusRunningHints["other"]
	}
	var b strings.Builder
	if snap.Running && len(snap.PIDs) > 0 {
		ids := make([]string, len(snap.PIDs))
		for i, p := range snap.PIDs {
			ids[i] = fmt.Sprintf("%d", p)
		}
		fmt.Fprintf(&b, "✓ Gateway is running (PID: %s)\n", strings.Join(ids, ", "))
		b.WriteString("  (Running manually, not as a system service)\n")
		b.WriteByte('\n')
		for _, line := range runHints {
			b.WriteString(line)
			b.WriteByte('\n')
		}
	} else {
		b.WriteString("✗ Gateway is not running\n")
		b.WriteByte('\n')
		b.WriteString("To start:\n")
		b.WriteString("  hermes gateway run      # Run in foreground\n")
		for _, line := range hints {
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	if lines := formatOtherProfiles(other, ActiveProfileName()); lines != "" {
		b.WriteByte('\n')
		b.WriteString(lines)
	}
	return b.String()
}

func formatOtherProfiles(others []Profile, current string) string {
	var shown []Profile
	for _, p := range others {
		if p.Name == current || !p.GatewayRunning {
			continue
		}
		shown = append(shown, p)
	}
	if len(shown) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Other profiles:\n")
	for _, p := range shown {
		fmt.Fprintf(&b, "  ✓ %-16s — PID %d\n", p.Name, p.PID)
	}
	return b.String()
}

// FormatGatewayList is official _gateway_list typography.
func FormatGatewayList(profiles []Profile, current string) string {
	if len(profiles) == 0 {
		return "No profiles found.\n"
	}
	var b strings.Builder
	b.WriteString("Gateways:\n")
	for _, p := range profiles {
		marker := checkMark(p.GatewayRunning)
		label := currentLabel(p.Name, current)
		head := fmt.Sprintf("  %s %-24s", marker, label)
		var rest string
		if p.GatewayRunning {
			if p.PID > 0 {
				rest = fmt.Sprintf("PID %d", p.PID)
			} else {
				rest = "served by the default multiplexer"
			}
		} else {
			rest = "not running"
		}
		fmt.Fprintf(&b, "%s — %s\n", head, rest)
	}
	return b.String()
}

// FormatAgentStatus is official default `hermes status` typography
// (summary only; --full/--deep are not rendered here).
func FormatAgentStatus(model, provider string, providers, platforms []string, gatewayRunning bool, gatewayText, jobs string) string {
	var b strings.Builder
	b.WriteByte('\n')
	b.WriteString(statusHeaderTop + "\n")
	b.WriteString(statusHeaderMid + "\n")
	b.WriteString(statusHeaderBot + "\n")
	b.WriteByte('\n')
	b.WriteString(kv("Model:", model) + "\n")
	b.WriteString(kv("Provider:", provider) + "\n")
	prov := "none connected"
	if len(providers) > 0 {
		prov = strings.Join(providers, ", ")
	}
	b.WriteString(kv("Providers:", prov) + "\n")
	b.WriteString(kvFlag("Gateway:", gatewayRunning, gatewayText, gatewayText) + "\n")
	plat := "none configured"
	if len(platforms) > 0 {
		plat = strings.Join(platforms, ", ")
	}
	b.WriteString(kv("Platforms:", plat) + "\n")
	b.WriteString(kv("Jobs:", jobs) + "\n")
	b.WriteByte('\n')
	b.WriteString("  Run 'hermes status --full' for every section\n")
	b.WriteByte('\n')
	return b.String()
}

// ConfiguredModelLabel is official _configured_model_label.
func ConfiguredModelLabel() string {
	user, err := config.LoadUser(home.ConfigPath())
	if err != nil || user == nil {
		return "(not set)"
	}
	raw, ok := user.Get("model")
	if !ok {
		return "(not set)"
	}
	switch t := raw.(type) {
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return "(not set)"
		}
		return s
	case *pyval.Map:
		for _, k := range []string{"default", "name"} {
			if s := strings.TrimSpace(strOf(t.M[k])); s != "" {
				return s
			}
		}
	}
	return "(not set)"
}

// ConfiguredProviderLabel is a file-only subset of _effective_provider_label:
// model.provider from config.yaml, else "auto". No auth/login probes.
func ConfiguredProviderLabel() string {
	user, err := config.LoadUser(home.ConfigPath())
	if err != nil || user == nil {
		return "auto"
	}
	raw, ok := user.Get("model")
	if !ok {
		return "auto"
	}
	if m, ok := raw.(*pyval.Map); ok {
		if s := strings.TrimSpace(strOf(m.M["provider"])); s != "" {
			return s
		}
	}
	return "auto"
}

// CronJobSummary is official _cron_summary.
func CronJobSummary(hermesHome string) string {
	jobsFile := filepath.Join(hermesHome, "cron", "jobs.json")
	raw, err := os.ReadFile(jobsFile)
	if err != nil {
		if os.IsNotExist(err) {
			return "0"
		}
		return "(error reading jobs file)"
	}
	s := strings.TrimPrefix(string(raw), "\ufeff")
	var f struct {
		Jobs []map[string]any `json:"jobs"`
	}
	if err := json.Unmarshal([]byte(s), &f); err != nil {
		return "(error reading jobs file)"
	}
	active := 0
	for _, j := range f.Jobs {
		enabled := true
		if v, ok := j["enabled"]; ok {
			if b, ok := v.(bool); ok {
				enabled = b
			}
		}
		if enabled {
			active++
		}
	}
	return fmt.Sprintf("%d active, %d total", active, len(f.Jobs))
}
