package lsp

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

var statusMarkers = map[string]string{
	"installed":   "✓",
	"missing":     "·",
	"manual-only": "?",
}

// ServiceInfo is the CLI status snapshot (no live clients in a fresh CLI process).
type ServiceInfo struct {
	Enabled          bool
	WaitMode         string
	WaitTimeout      float64
	InstallStrategy  string
	Clients          []map[string]any
	Broken           []string
	DisabledServers  []string
	UntrustedSkipped [][2]string
}

// LoadServiceInfo mirrors create_from_config().get_status() for a fresh process.
func LoadServiceInfo() ServiceInfo {
	info := ServiceInfo{
		Enabled:         true,
		WaitMode:        "document",
		WaitTimeout:     5.0,
		InstallStrategy: "auto",
		Clients:         nil,
		Broken:          nil,
		DisabledServers: nil,
	}
	user, err := config.Load(home.ConfigPath())
	if err != nil || user == nil {
		return info
	}
	raw, ok := user.Get("lsp")
	if !ok || raw == nil {
		return info
	}
	m, ok := raw.(*pyval.Map)
	if !ok || m == nil {
		return info
	}
	if v, ok := m.Get("enabled"); ok && v != nil {
		switch x := v.(type) {
		case bool:
			info.Enabled = x
		case string:
			info.Enabled = x != "false" && x != "0"
		}
	}
	if v, ok := m.Get("wait_mode"); ok && v != nil {
		info.WaitMode = fmt.Sprint(v)
	}
	if v, ok := m.Get("wait_timeout"); ok && v != nil {
		switch x := v.(type) {
		case float64:
			info.WaitTimeout = x
		case int:
			info.WaitTimeout = float64(x)
		case int64:
			info.WaitTimeout = float64(x)
		}
	}
	if v, ok := m.Get("install_strategy"); ok && v != nil {
		info.InstallStrategy = fmt.Sprint(v)
	}
	if v, ok := m.Get("servers"); ok {
		if sm, ok := v.(*pyval.Map); ok {
			for _, name := range sm.Keys {
				cfg, _ := sm.Get(name)
				if cm, ok := cfg.(*pyval.Map); ok {
					if d, ok := cm.Get("disabled"); ok {
						if b, ok := d.(bool); ok && b {
							info.DisabledServers = append(info.DisabledServers, name)
						}
					}
				}
			}
		}
	}
	return info
}

func formatExtSummary(exts []string) string {
	if len(exts) <= 5 {
		return strings.Join(exts, ", ")
	}
	return strings.Join(exts[:5], ", ") + fmt.Sprintf(", … (+%d)", len(exts)-5)
}


func pyBool(b bool) string {
	if b {
		return "True"
	}
	return "False"
}

func pyFloatStr(f float64) string {
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}

// FormatStatus is official _cmd_status text mode.
func FormatStatus(info ServiceInfo) string {
	servers := BuiltinServers()
	out := []string{"LSP Service", "===========", fmt.Sprintf("  enabled:         %s", pyBool(info.Enabled))}
	out = append(out,
		fmt.Sprintf("  wait_mode:       %s", info.WaitMode),
		fmt.Sprintf("  wait_timeout:    %ss", pyFloatStr(info.WaitTimeout)),
		fmt.Sprintf("  install_strategy:%s", info.InstallStrategy),
	)
	if len(info.Clients) == 0 {
		out = append(out, "  active clients:  none")
	} else {
		out = append(out, fmt.Sprintf("  active clients:  %d", len(info.Clients)))
		for _, c := range info.Clients {
			out = append(out, fmt.Sprintf("    - %-20s state=%-10v root=%v", c["server_id"], c["state"], c["workspace_root"]))
		}
	}
	if len(info.Broken) > 0 {
		out = append(out, fmt.Sprintf("  broken pairs:    %d", len(info.Broken)))
		for _, b := range info.Broken {
			out = append(out, "    - "+b)
		}
	}
	if len(info.DisabledServers) > 0 {
		out = append(out, "  disabled in cfg: "+strings.Join(info.DisabledServers, ", "))
	}
	if warns := BackendWarnings(); len(warns) > 0 {
		out = append(out, "", "Backend warnings", "================")
		for _, w := range warns {
			out = append(out, "  ! "+w)
		}
	}
	out = append(out, "", "Registered Servers", "==================")
	for _, s := range servers {
		status := StatusForServer(s.ID)
		marker := statusMarkers[status]
		if marker == "" {
			marker = " "
		}
		out = append(out, fmt.Sprintf("  %s %-24s [%s] %s", marker, s.ID, padStatus(status), formatExtSummary(s.Extensions)))
		if s.Description != "" {
			gate := "  [trusted workspaces only]"
			if UntrustedSafe(s.ID) {
				gate = ""
			}
			out = append(out, "      "+s.Description+gate)
		}
	}
	return strings.Join(out, "\n") + "\n"
}

func padStatus(s string) string {
	if len(s) >= 11 {
		return s
	}
	return s + strings.Repeat(" ", 11-len(s))
}

// FormatStatusJSON is official _cmd_status --json.
func FormatStatusJSON(info ServiceInfo) string {
	servers := BuiltinServers()
	registry := make([]map[string]any, 0, len(servers))
	for _, s := range servers {
		registry = append(registry, map[string]any{
			"server_id":     s.ID,
			"extensions":    append([]string(nil), s.Extensions...),
			"description":   s.Description,
			"binary_status": StatusForServer(s.ID),
		})
	}
	svc := map[string]any{
		"enabled":               info.Enabled,
		"wait_mode":             info.WaitMode,
		"wait_timeout":          info.WaitTimeout,
		"install_strategy":      info.InstallStrategy,
		"clients":               info.Clients,
		"broken":                info.Broken,
		"disabled_servers":      info.DisabledServers,
		"broken_retry_seconds":  0.0,
		"warmup_timeout":        0.0,
		"exclude_roots":         []any{},
		"trusted_workspaces":    []any{},
		"untrusted_skipped":     []any{},
	}
	if info.Clients == nil {
		svc["clients"] = []any{}
	}
	if info.Broken == nil {
		svc["broken"] = []any{}
	}
	if info.DisabledServers == nil {
		svc["disabled_servers"] = []any{}
	}
	b, _ := json.MarshalIndent(map[string]any{"service": svc, "registry": registry}, "", "  ")
	return string(b) + "\n"
}

// FormatList is official _cmd_list.
func FormatList(installedOnly bool) string {
	var b strings.Builder
	for _, s := range BuiltinServers() {
		status := StatusForServer(s.ID)
		if installedOnly && status != "installed" {
			continue
		}
		fmt.Fprintf(&b, "%-24s [%s] %s\n", s.ID, padStatus(status), strings.Join(s.Extensions, ","))
	}
	return b.String()
}

// BackendWarnings mirrors _backend_warnings.
func BackendWarnings() []string {
	if ExistingBinary("bash-language-server") != "" {
		if _, err := exec.LookPath("shellcheck"); err != nil {
			return []string{"bash-language-server is installed but shellcheck is missing — " +
				"diagnostics will be empty (apt: shellcheck, brew: shellcheck, scoop: shellcheck)."}
		}
	}
	return nil
}


