package plugins

import (
	"encoding/binary"
	"os"
	"runtime"
	"strings"
)

// testUninstallRegistryLookup, when set (tests only), simulates uninstall_registry
// DisplayVersion for a DisplayName prefix. Production leaves this nil.
var testUninstallRegistryLookup func(displayNamePrefix string) (version string, ok bool)

func versionDisplayNamePrefix(block map[string]any) string {
	ver, _ := block["version"].(map[string]any)
	if ver == nil {
		return ""
	}
	return asString(ver["display_name_prefix"])
}

// readUninstallRegistryVersionFixture is official _uninstall_registry_version off-Windows:
// UNAVAILABLE unless a test hook supplies fixture entries (never reads a real registry).
func readUninstallRegistryVersionFixture(block map[string]any) (string, bool) {
	if runtime.GOOS == "windows" {
		// Real winreg leftover (official ctypes/winreg path).
		return "", false
	}
	prefix := versionDisplayNamePrefix(block)
	if prefix == "" || testUninstallRegistryLookup == nil {
		return "", false
	}
	return testUninstallRegistryLookup(prefix)
}

// readPEFileVersion finds VS_FIXEDFILEINFO (signature 0xFEEF04BD) and returns
// official FileVersion "MS>>16.MS&FFFF.LS>>16.LS&FFFF". Works from fixtures on any OS;
// missing resource → unavailable (same outcome as official non-Windows API path).
func readPEFileVersion(path string) (string, bool) {
	data, err := os.ReadFile(path)
	if err != nil || len(data) < 64 {
		return "", false
	}
	// Must look like PE: MZ + PE signature.
	if data[0] != 'M' || data[1] != 'Z' {
		return "", false
	}
	e_lfanew := binary.LittleEndian.Uint32(data[0x3c:0x40])
	if int(e_lfanew)+4 >= len(data) || string(data[e_lfanew:e_lfanew+4]) != "PE\x00\x00" {
		return "", false
	}
	sig := []byte{0xbd, 0x04, 0xef, 0xfe} // 0xFEEF04BD LE
	for i := 0; i+52 <= len(data); i++ {
		if data[i] == sig[0] && data[i+1] == sig[1] && data[i+2] == sig[2] && data[i+3] == sig[3] {
			ms := binary.LittleEndian.Uint32(data[i+8 : i+12])
			ls := binary.LittleEndian.Uint32(data[i+12 : i+16])
			ver := formatPEVersion(ms, ls)
			if ver != "0.0.0.0" {
				return ver, true
			}
		}
	}
	return "", false
}

func formatPEVersion(ms, ls uint32) string {
	return strings.Join([]string{
		itoaU32(ms >> 16),
		itoaU32(ms & 0xffff),
		itoaU32(ls >> 16),
		itoaU32(ls & 0xffff),
	}, ".")
}

func itoaU32(v uint32) string {
	if v == 0 {
		return "0"
	}
	var buf [10]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}
