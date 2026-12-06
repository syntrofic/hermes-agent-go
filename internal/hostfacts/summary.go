// Package hostfacts is official hermes_platform.host.summary for machine.facts.
package hostfacts

import (
	"bufio"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

// Summary is the machine.facts payload (full_name excluded by the RPC handler).
type Summary struct {
	Machine        map[string]any `json:"machine"`
	MachineKind    string         `json:"machine_kind"`
	HasNvidiaGPU   bool           `json:"has_nvidia_gpu"`
	NvidiaPlatform any            `json:"nvidia_platform"` // string or null
	Locale         any            `json:"locale"`          // string or null
	FullName       any            `json:"full_name"`       // string or null; stripped by RPC
}

var (
	mu       sync.Mutex
	override *Summary
	// ProcRoot is /proc (tests point at a fixture tree).
	ProcRoot = "/proc"
	// SysRoot is /sys (GPU class).
	SysRoot = "/sys"
	// LocaleConf paths (Linux), official order.
	LocalePaths = []string{"/etc/locale.conf", "/etc/default/locale"}
)

// SetOverride replaces Summary() for tests; pass nil to clear.
func SetOverride(s *Summary) {
	mu.Lock()
	override = s
	mu.Unlock()
}

// Read returns the live host summary (or the test override).
func Read() Summary {
	mu.Lock()
	o := override
	mu.Unlock()
	if o != nil {
		return *o
	}
	return measure()
}

func measure() Summary {
	osFamily := osFamily()
	arch := nativeArch()
	gpu := gpuClass()
	cpu := cpuModel()
	ram := ramTotalBytes()
	vendor := cpuVendor()
	machine := map[string]any{}
	put := func(k string, v any) {
		switch x := v.(type) {
		case nil:
			return
		case string:
			if x == "" {
				return
			}
		}
		machine[k] = v
	}
	put("os_family", osFamily)
	put("os_release", osRelease(osFamily))
	put("native_arch", arch)
	put("cpu_model", cpu)
	if ram != nil {
		put("ram_gb", int(roundGB(*ram)))
	}
	if gpu != "" && gpu != "unknown" {
		put("gpu_class", gpu)
	}
	put("vendor", vendor)
	// Official keeps false (only None/"" are dropped).
	machine["wsl"] = isWSL()
	machine["container"] = isContainer()
	loc := locale()
	var locale any
	if loc != "" {
		locale = loc
	}
	return Summary{
		Machine:        machine,
		MachineKind:    machineKind(osFamily),
		HasNvidiaGPU:   gpu == "nvidia",
		NvidiaPlatform: nvidiaPlatform(osFamily, arch, cpu, gpu),
		Locale:         locale,
		FullName:       fullName(),
	}
}

func osFamily() string {
	switch runtime.GOOS {
	case "windows":
		return "win32"
	case "darwin":
		return "darwin"
	default:
		// Official: linux* incl. android via startswith("linux")
		return "linux"
	}
}

func nativeArch() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x86_64"
	case "arm64":
		return "arm64"
	case "386":
		return "x86"
	default:
		return runtime.GOARCH
	}
}

func machineKind(osFamily string) string {
	switch osFamily {
	case "darwin":
		return "Mac"
	case "win32":
		return "PC"
	default:
		return "computer"
	}
}

func osRelease(osFamily string) string {
	switch osFamily {
	case "darwin":
		return readFirstLine("/System/Library/CoreServices/SystemVersion.plist") // best-effort; usually empty here
	case "win32":
		return ""
	default:
		// Official _os_release linux: platform.freedesktop_os_release PRETTY_NAME / NAME+VERSION
		if v := parseOSRelease(filepath.Join(filepath.Dir(ProcRoot), "etc", "os-release")); v != "" {
			return v
		}
		return parseOSRelease("/etc/os-release")
	}
}

func parseOSRelease(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	vals := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		vals[k] = strings.Trim(v, `"'`)
	}
	if p := vals["PRETTY_NAME"]; p != "" {
		return p
	}
	name, ver := vals["NAME"], vals["VERSION"]
	if name != "" && ver != "" {
		return name + " " + ver
	}
	return name
}

func cpuModel() string {
	if runtime.GOOS == "linux" {
		return parseCPUInfo(readFile(filepath.Join(ProcRoot, "cpuinfo")))
	}
	return ""
}

func parseCPUInfo(text string) string {
	var model, hardware, implementer string
	for _, line := range strings.Split(text, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		switch k {
		case "model name":
			if model == "" {
				model = v
			}
		case "Hardware":
			hardware = v
		case "CPU implementer":
			implementer = v
		}
	}
	if model != "" {
		return model
	}
	if hardware != "" {
		return hardware
	}
	_ = implementer
	return ""
}

func cpuVendor() string {
	if runtime.GOOS != "linux" {
		return ""
	}
	text := readFile(filepath.Join(ProcRoot, "cpuinfo"))
	for _, line := range strings.Split(text, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		if strings.TrimSpace(k) == "vendor_id" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func ramTotalBytes() *uint64 {
	if runtime.GOOS != "linux" {
		return nil
	}
	text := readFile(filepath.Join(ProcRoot, "meminfo"))
	for _, line := range strings.Split(text, "\n") {
		if !strings.HasPrefix(line, "MemTotal:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return nil
		}
		kb, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			return nil
		}
		b := kb * 1024
		return &b
	}
	return nil
}

func roundGB(b uint64) float64 { return float64(b) / float64(1<<30) }

func gpuClass() string {
	if runtime.GOOS != "linux" {
		return "unknown"
	}
	entries, err := os.ReadDir(filepath.Join(SysRoot, "class", "drm"))
	if err != nil {
		return "unknown"
	}
	vendors := map[string]bool{}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "card") || strings.Contains(name, "-") {
			continue
		}
		vendorPath := filepath.Join(SysRoot, "class", "drm", name, "device", "vendor")
		raw := strings.TrimSpace(readFile(vendorPath))
		if raw == "" {
			continue
		}
		vendors[strings.ToLower(raw)] = true
	}
	// Official classify_gpu_vendors priority.
	if vendors["0x10de"] {
		return "nvidia"
	}
	if vendors["0x1002"] || vendors["0x1022"] {
		return "amd"
	}
	if vendors["0x8086"] {
		return "intel"
	}
	if len(vendors) == 0 {
		return "unknown"
	}
	return "other"
}

func nvidiaPlatform(osFamily, arch, cpu, gpu string) any {
	if gpu != "nvidia" {
		return nil
	}
	// Discrete unless DGX/RTX spark markers (rare); match official default.
	return "discrete"
}

func isWSL() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	v := strings.ToLower(readFile(filepath.Join(ProcRoot, "version")))
	return strings.Contains(v, "microsoft") || strings.Contains(v, "wsl")
}

func isContainer() bool {
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}
	c := readFile(filepath.Join(ProcRoot, "1", "cgroup"))
	return strings.Contains(c, "docker") || strings.Contains(c, "containerd") || strings.Contains(c, "kubepods")
}

func locale() string {
	if runtime.GOOS != "linux" {
		return ""
	}
	for _, path := range LocalePaths {
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			k, v, ok := strings.Cut(line, "=")
			if ok && k == "LANG" && v != "" {
				f.Close()
				v = strings.Trim(v, `"'`)
				v = strings.SplitN(v, ".", 2)[0]
				return strings.ReplaceAll(v, "_", "-")
			}
		}
		f.Close()
	}
	return ""
}

var nonNames = map[string]bool{
	"admin": true, "administrator": true, "default": true, "guest": true,
	"me": true, "owner": true, "root": true, "test": true, "user": true,
}

func fullName() any {
	u, err := user.Current()
	if err != nil {
		return nil
	}
	login := u.Username
	full := strings.TrimSpace(strings.SplitN(u.Name, ",", 2)[0])
	name := strings.Join(strings.Fields(full), " ")
	if len(name) < 2 || len(name) > 40 {
		return nil
	}
	lower := strings.ToLower(name)
	if nonNames[lower] || lower == strings.ToLower(login) {
		return nil
	}
	if strings.ContainsAny(name, "0123456789_@/\\") {
		return nil
	}
	if name == strings.ToLower(name) && name != strings.ToUpper(name) {
		return nil
	}
	return name
}

func readFile(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	if len(b) > 65536 {
		b = b[:65536]
	}
	return string(b)
}

func readFirstLine(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	if sc.Scan() {
		return strings.TrimSpace(sc.Text())
	}
	return ""
}
