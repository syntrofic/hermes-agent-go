// Package hostfacts is official hermes_platform.host.summary for machine.facts.
package hostfacts

import (
	"bufio"
	"math"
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
	if ram != nil && *ram > 0 {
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
	nvidia := nvidiaPlatform(osFamily, arch, cpu, gpu)
	kind := machineKind(osFamily)
	if nvidia == "dgx_spark" || nvidia == "rtx_spark" {
		kind = "Spark"
	}
	return Summary{
		Machine:        machine,
		MachineKind:    kind,
		HasNvidiaGPU:   gpu == "nvidia",
		NvidiaPlatform: nvidia,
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
		if translatedARM() {
			return "arm64"
		}
		return "amd64"
	case "arm64":
		return "arm64"
	case "386":
		return "x86"
	default:
		return "unknown"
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

func osRelease(_ string) string { return kernelRelease() }

// A nonstandard ProcRoot supplies an isolated Linux fixture on any host.
func procFacts() bool { return runtime.GOOS == "linux" || ProcRoot != "/proc" }

func cpuModel() string {
	if !procFacts() {
		model, _ := nativeCPU()
		return model
	}
	if name := parseCPUInfo(readFile(filepath.Join(ProcRoot, "cpuinfo"))); name != "" {
		return name
	}
	return strings.TrimSpace(strings.NewReplacer("\x00", "", "_", " ").Replace(readFile(filepath.Join(ProcRoot, "device-tree", "model"))))
}

func parseCPUInfo(text string) string {
	for _, key := range []string{"model name", "hardware"} {
		for _, line := range strings.Split(text, "\n") {
			if strings.HasPrefix(strings.ToLower(line), key) {
				if _, v, ok := strings.Cut(line, ":"); ok {
					return strings.TrimSpace(v)
				}
			}
		}
	}
	return ""
}

func cpuVendor() string {
	if !procFacts() {
		_, vendor := nativeCPU()
		return vendor
	}
	fields := map[string]string{}
	for _, line := range strings.Split(readFile(filepath.Join(ProcRoot, "cpuinfo")), "\n") {
		if k, v, ok := strings.Cut(line, ":"); ok {
			fields[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	if v := fields["vendor_id"]; v != "" {
		return v
	}
	impl, _ := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(fields["CPU implementer"]), "0x"), 16, 32)
	return map[uint64]string{0x41: "ARM", 0x42: "Broadcom", 0x43: "Cavium", 0x46: "Fujitsu", 0x48: "HiSilicon", 0x4e: "NVIDIA", 0x50: "Ampere", 0x51: "Qualcomm", 0x61: "Apple", 0x69: "Intel", 0xc0: "Ampere"}[impl]
}

func ramTotalBytes() *uint64 {
	if !procFacts() {
		return nativeRAM()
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

func roundGB(b uint64) float64 { return math.RoundToEven(float64(b) / float64(1<<30)) }

func gpuClass() string {
	if !procFacts() {
		if runtime.GOOS == "darwin" && nativeArch() == "arm64" {
			return "apple_silicon"
		}
		return "unknown"
	}
	if _, err := os.Stat(filepath.Join(ProcRoot, "driver/nvidia/version")); err == nil {
		return "nvidia"
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(ProcRoot), "usr/lib/wsl/lib/libcuda.so.1")); err == nil {
		return "nvidia"
	}
	root := filepath.Join(SysRoot, "class", "drm")
	entries, err := os.ReadDir(root)
	if err != nil {
		return "unknown"
	}
	vendors := map[string]bool{}
	cards := 0
	for _, e := range entries[:min(len(entries), 64)] {
		name := e.Name()
		if !strings.HasPrefix(name, "card") || strings.Contains(name, "-") {
			continue
		}
		v := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(readFile(filepath.Join(root, name, "device/vendor")))), "0x")
		if v != "" {
			vendors[v] = true
		}
		cards++
		if cards == 16 {
			break
		}
	}
	if cards > 0 && len(vendors) == 0 {
		return "unknown"
	}
	for _, vendor := range [][2]string{{"10de", "nvidia"}, {"1002", "amd"}, {"8086", "intel"}} {
		if vendors[vendor[0]] {
			return vendor[1]
		}
	}
	return "none"
}

func nvidiaPlatform(osFamily, arch, cpu, gpu string) any {
	marker := strings.ToUpper(strings.ReplaceAll(cpu, "_", " "))
	if arch == "arm64" && osFamily == "win32" && strings.Contains(marker, "N1X") {
		return "rtx_spark"
	}
	if arch == "arm64" && osFamily == "linux" {
		paths, _ := filepath.Glob(filepath.Join(ProcRoot, "driver/nvidia/gpus/*/information"))
		for _, p := range paths {
			for _, line := range strings.Split(readFile(p), "\n") {
				if strings.HasPrefix(line, "Model:") {
					marker += " " + strings.ToUpper(line)
					break
				}
			}
		}
		if strings.Contains(marker, "GB10") || strings.Contains(marker, "DGX SPARK") {
			return "dgx_spark"
		}
	}
	if gpu == "nvidia" {
		return "discrete"
	}
	return nil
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
