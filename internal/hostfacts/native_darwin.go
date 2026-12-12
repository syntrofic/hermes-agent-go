package hostfacts

import (
	"runtime"
	"strings"

	"golang.org/x/sys/unix"
)

func macString(key string) string {
	v, _ := unix.Sysctl(key)
	return strings.TrimSpace(v)
}

func nativeCPU() (model, vendor string) {
	model = macString("machdep.cpu.brand_string")
	if nativeArch() == "arm64" {
		return model, "Apple"
	}
	return model, macString("machdep.cpu.vendor")
}

func translatedARM() bool {
	if runtime.GOARCH != "amd64" {
		return false
	}
	v, _ := unix.SysctlUint32("sysctl.proc_translated")
	return v == 1
}

func nativeRAM() *uint64 {
	v, err := unix.SysctlUint64("hw.memsize")
	if err != nil || v == 0 {
		return nil
	}
	return &v
}

func kernelRelease() string {
	if v := macString("kern.osproductversion"); v != "" {
		return v
	}
	return macString("kern.osrelease")
}
