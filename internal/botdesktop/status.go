package botdesktop

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

const Unsupported = "Bot Desktop runs on Linux gateway hosts only"

var required = []string{"Xvnc", "xfwm4", "xfce4-panel", "xfdesktop", "xfsettingsd", "dbus-run-session", "xauth", "xdpyinfo", "setxkbmap", "xprop"}

type options struct {
	name, geometry, backend, placement string
	need                               int
	idle                               float64
	err                                error
}

func (d Desktop) settings() options {
	o := options{name: "default", geometry: "1440x900", backend: "local", placement: "gateway", need: 1536, idle: 30}
	if filepath.Base(filepath.Dir(d.Home)) == "profiles" {
		o.name = filepath.Base(d.Home)
	}
	cfg, err := config.Load(filepath.Join(d.Home, "config.yaml"))
	if err != nil {
		o.err = errors.New("cannot read desktop placement policy")
		return o
	}
	read := func(k ...string) string {
		v, _ := config.GetNested(cfg, k)
		s, _ := v.(string)
		return strings.TrimSpace(s)
	}
	if v := read("bot_desktop", "geometry"); v != "" {
		o.geometry = v
	}
	if sec, ok := cfg.M["bot_desktop"].(*pyval.Map); ok {
		if n, ok := sec.M["min_free_memory_mb"].(int64); ok {
			o.need = max(0, int(n))
		}
		switch x := sec.M["idle_stop_minutes"].(type) {
		case int64:
			o.idle = float64(x)
		case float64:
			o.idle = x
		}
	}
	if backend := read("terminal", "backend"); backend != "" {
		o.backend = strings.ToLower(backend)
	}
	if v := strings.TrimSpace(os.Getenv("TERMINAL_ENV")); v != "" {
		o.backend = strings.ToLower(v)
	}
	// A sandbox profile must never accidentally start an X server outside
	// its selected backend. An explicit gateway placement opts into the host.
	if o.backend != "local" && read("bot_desktop", "placement") != "gateway" {
		o.placement = "terminal:" + o.backend
		o.err = fmt.Errorf("terminal.backend is %s and a desktop stream is unavailable in that sandbox. Set bot_desktop.placement: gateway to allow that explicitly.", o.backend)
	}
	return o
}

func missing(supported bool) []string {
	absent := []string{}
	for _, bin := range required {
		if _, err := exec.LookPath(bin); !supported || err != nil {
			absent = append(absent, bin)
		}
	}
	return absent
}

func memory() (available, limit int64) {
	available, limit = -1, -1
	if raw, err := os.ReadFile("/proc/meminfo"); err == nil {
		for line := range strings.SplitSeq(string(raw), "\n") {
			f := strings.Fields(line)
			if len(f) < 2 {
				continue
			}
			n, e := strconv.ParseInt(f[1], 10, 64)
			if e != nil {
				continue
			}
			switch f[0] {
			case "MemAvailable:":
				available = n >> 10
			case "MemTotal:":
				limit = n >> 10
			}
		}
	}
	read := func(path string) int64 {
		b, e := os.ReadFile(path)
		if e != nil {
			return -1
		}
		n, e := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
		if e != nil || n > 1<<60 {
			return -1
		}
		return n
	}
	for _, pair := range [][2]string{{"memory.max", "memory.current"}, {"memory/memory.limit_in_bytes", "memory/memory.usage_in_bytes"}} {
		m, n := read("/sys/fs/cgroup/"+pair[0]), read("/sys/fs/cgroup/"+pair[1])
		if m <= 0 || n < 0 {
			continue
		}
		left := max(0, (m-n)>>20)
		if available < 0 || left < available {
			available = left
		}
		limit = m >> 20
		break
	}
	return
}

func memoryBlocker(free, limit int64, need int) string {
	if free < 0 || free >= int64(need) {
		return ""
	}
	total := ""
	if limit > 0 {
		total = fmt.Sprintf(" of %d MB", limit)
	}
	return fmt.Sprintf("Not enough free memory for a desktop: %d MB available%s, %d MB needed (bot_desktop.min_free_memory_mb)", free, total, need)
}

func (d Desktop) Snapshot() map[string]any { return d.snapshot(runtime.GOOS == "linux") }

func (d Desktop) snapshot(supported bool) map[string]any {
	o := d.settings()
	absent := missing(supported)
	result := map[string]any{"profile": o.name, "supported": supported, "installed": len(absent) == 0, "missing": absent,
		"running": false, "pid": nil, "display": nil, "socket": nil, "geometry": o.geometry, "install_command": nil,
		"browser": nil, "blocker": nil, "memory_available_mb": nil, "memory_limit_mb": nil, "placement": o.placement,
		"image_switch": nil, "lease": d.Lease().Public(), "profile_key": d.Home}
	if o.err != nil {
		result["blocker"] = o.err.Error()
		return result
	}
	if !supported {
		return result
	}
	if len(absent) > 0 {
		if action := packageCommand(); len(action) > 0 {
			result["install_command"] = strings.Join(action, " ")
		}
	}
	for _, bin := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser"} {
		if path, err := exec.LookPath(bin); err == nil {
			result["browser"] = path
			break
		}
	}
	free, limit := memory()
	if free >= 0 {
		result["memory_available_mb"] = free
	}
	if limit >= 0 {
		result["memory_limit_mb"] = limit
	}
	if pid, display := d.process(); pid != 0 {
		result["pid"] = pid
		result["display"] = display
		result["running"] = true
		if socket := d.Socket(); socket != "" {
			result["socket"] = socket
		}
	} else if len(absent) == 0 {
		if why := memoryBlocker(free, limit, o.need); why != "" {
			result["blocker"] = why
		}
	}
	return result
}
