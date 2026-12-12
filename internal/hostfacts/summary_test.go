package hostfacts

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseCPUAndMemFromProc(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "proc"), 0o755)
	os.WriteFile(filepath.Join(root, "proc", "cpuinfo"), []byte("processor\t: 0\nvendor_id\t: GenuineIntel\nmodel name\t: Fixture CPU\n"), 0o644)
	os.WriteFile(filepath.Join(root, "proc", "meminfo"), []byte("MemTotal:       16777216 kB\n"), 0o644)
	os.WriteFile(filepath.Join(root, "proc", "version"), []byte("Linux version 6.1.0\n"), 0o644)
	os.MkdirAll(filepath.Join(root, "proc", "1"), 0o755)
	os.WriteFile(filepath.Join(root, "proc", "1", "cgroup"), []byte("0::/\n"), 0o644)
	oldP, oldS := ProcRoot, SysRoot
	ProcRoot = filepath.Join(root, "proc")
	SysRoot = filepath.Join(root, "sys")
	t.Cleanup(func() { ProcRoot, SysRoot = oldP, oldS })
	if got := cpuModel(); got != "Fixture CPU" {
		t.Fatalf("cpu %q", got)
	}
	if got := cpuVendor(); got != "GenuineIntel" {
		t.Fatalf("vendor %q", got)
	}
	ram := ramTotalBytes()
	if ram == nil || *ram != 16777216*1024 {
		t.Fatalf("ram %#v", ram)
	}
}

func TestARMDeviceTreeAndGPU(t *testing.T) {
	root := t.TempDir()
	oldP, oldS := ProcRoot, SysRoot
	ProcRoot, SysRoot = filepath.Join(root, "proc"), filepath.Join(root, "sys")
	t.Cleanup(func() { ProcRoot, SysRoot = oldP, oldS })
	write := func(name, value string) {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(value), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("proc/device-tree/model", "DGX_Spark\x00")
	write("proc/cpuinfo", "CPU implementer : 0x4e\n")
	write("sys/class/drm/card0/device/vendor", "0x8086")
	write("sys/class/drm/card1/device/vendor", "0x10DE")
	if cpuModel() != "DGX Spark" || cpuVendor() != "NVIDIA" || gpuClass() != "nvidia" || nvidiaPlatform("linux", "arm64", cpuModel(), gpuClass()) != "dgx_spark" {
		t.Error("wrong ARM facts")
	}
	if roundGB(5<<29) != 2 || roundGB(7<<29) != 4 {
		t.Error("expected ties to even")
	}
}
