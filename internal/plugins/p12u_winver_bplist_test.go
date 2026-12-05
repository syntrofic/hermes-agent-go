package plugins

import (
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Official plistlib FMT_BINARY of
// {CFBundleShortVersionString: "3.1.4", CFBundleVersion: "314"}.
const testonlyBplistHex = "62706c6973743030d2010203045f101a434642756e646c6553686f727456657273696f6e537472696e675f100f434642756e646c6556657273696f6e55332e312e3453333134080d2a3c420000000000000101000000000000000500000000000000000000000000000046"

func writeFakeAppBundleBplist(t *testing.T, root, bplistHex string) string {
	t.Helper()
	bundle := filepath.Join(root, "Applications", "Thing.app")
	contents := filepath.Join(bundle, "Contents")
	if err := os.MkdirAll(contents, 0o755); err != nil {
		t.Fatal(err)
	}
	raw, err := hex.DecodeString(bplistHex)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(contents, "Info.plist"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return bundle
}

func TestBinaryPlistVersionInspect(t *testing.T) {
	root := t.TempDir()
	bundle := writeFakeAppBundleBplist(t, root, testonlyBplistHex)
	ver, ok := readPlistVersion(bundle)
	if !ok || ver != "3.1.4" {
		t.Fatalf("bplist version: got %q ok=%v", ver, ok)
	}
	raw := map[string]any{
		"app": map[string]any{
			"darwin": map[string]any{
				"presence": "bundle",
				"location": bundle,
				"version":  map[string]any{"kind": "plist"},
			},
		},
		"requires": map[string]any{"app": true, "min_version": "3.1.4"},
	}
	got := availabilityFor(raw, "darwin")
	if got.state != "available" || got.version != "3.1.4" {
		t.Fatalf("available: %+v", got)
	}
	raw["requires"] = map[string]any{"app": true, "min_version": "9.0.0"}
	got2 := availabilityFor(raw, "darwin")
	if got2.state != "version_too_old" || got2.version != "3.1.4" {
		t.Fatalf("too old: %+v", got2)
	}
}

func writeFakePEWithFileVersion(t *testing.T, path string, major, minor, build, rev uint16) {
	t.Helper()
	buf := make([]byte, 64)
	buf[0], buf[1] = 'M', 'Z'
	binary.LittleEndian.PutUint32(buf[0x3c:], 64)
	pe := make([]byte, 24)
	copy(pe[0:4], "PE\x00\x00")
	out := append(buf, pe...)
	for len(out)%4 != 0 {
		out = append(out, 0)
	}
	vs := make([]byte, 52)
	binary.LittleEndian.PutUint32(vs[0:], 0xFEEF04BD)
	binary.LittleEndian.PutUint32(vs[4:], 0x00010000)
	binary.LittleEndian.PutUint32(vs[8:], uint32(major)<<16|uint32(minor))
	binary.LittleEndian.PutUint32(vs[12:], uint32(build)<<16|uint32(rev))
	out = append(out, vs...)
	if err := os.WriteFile(path, out, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPEResourceVersionInspectFixture(t *testing.T) {
	root := t.TempDir()
	exe := filepath.Join(root, "TESTONLY-thing.exe")
	writeFakePEWithFileVersion(t, exe, 1, 2, 3, 4)
	ver, ok := readPEFileVersion(exe)
	if !ok || ver != "1.2.3.4" {
		t.Fatalf("pe version: got %q ok=%v", ver, ok)
	}
	raw := map[string]any{
		"app": map[string]any{
			"win32": map[string]any{
				"presence": "executable",
				"location": exe,
				"version":  map[string]any{"kind": "pe_resource"},
			},
		},
		"requires": map[string]any{"app": true, "min_version": "1.2.3.4"},
	}
	got := availabilityFor(raw, "win32")
	if got.state != "available" || got.version != "1.2.3.4" {
		t.Fatalf("pe available: %+v", got)
	}
	raw["requires"] = map[string]any{"app": true, "min_version": "2.0"}
	got2 := availabilityFor(raw, "win32")
	if got2.state != "version_too_old" || got2.version != "1.2.3.4" {
		t.Fatalf("pe too old: %+v", got2)
	}
}

func TestPEResourceMissingYieldsVersionTooOld(t *testing.T) {
	root := t.TempDir()
	exe := filepath.Join(root, "TESTONLY-bare.exe")
	buf := make([]byte, 64)
	buf[0], buf[1] = 'M', 'Z'
	binary.LittleEndian.PutUint32(buf[0x3c:], 64)
	pe := make([]byte, 24)
	copy(pe[0:4], "PE\x00\x00")
	if err := os.WriteFile(exe, append(buf, pe...), 0o644); err != nil {
		t.Fatal(err)
	}
	raw := map[string]any{
		"app": map[string]any{
			"win32": map[string]any{
				"presence": "executable",
				"location": exe,
				"version":  map[string]any{"kind": "pe_resource"},
			},
		},
		"requires": map[string]any{"app": true, "min_version": "1.0"},
	}
	got := availabilityFor(raw, "win32")
	if got.state != "version_too_old" || got.version != "" {
		t.Fatalf("missing pe resource: %+v", got)
	}
}

func TestUninstallRegistryFixtureTypography(t *testing.T) {
	testUninstallRegistryLookup = func(prefix string) (string, bool) {
		if prefix == "TESTONLY-Thing" {
			return "5.6.7", true
		}
		return "", false
	}
	t.Cleanup(func() { testUninstallRegistryLookup = nil })

	root := t.TempDir()
	exe := filepath.Join(root, "TESTONLY-thing.exe")
	if err := os.WriteFile(exe, []byte("MZ"), 0o644); err != nil {
		t.Fatal(err)
	}
	raw := map[string]any{
		"app": map[string]any{
			"win32": map[string]any{
				"presence": "executable",
				"location": exe,
				"version": map[string]any{
					"kind":                "uninstall_registry",
					"display_name_prefix": "TESTONLY-Thing",
				},
			},
		},
		"requires": map[string]any{"app": true, "min_version": "5.6.7"},
	}
	got := availabilityFor(raw, "win32")
	if got.state != "available" || got.version != "5.6.7" {
		t.Fatalf("uninstall available: %+v", got)
	}
	detail := formatAvailDetail(got)
	if !strings.HasPrefix(detail, "available, version 5.6.7, path ") {
		t.Fatalf("detail typography: %q", detail)
	}
	raw["requires"] = map[string]any{"app": true, "min_version": "9.0"}
	got2 := availabilityFor(raw, "win32")
	if got2.state != "version_too_old" || got2.version != "5.6.7" {
		t.Fatalf("uninstall too old: %+v", got2)
	}
}

func TestUninstallRegistryRequiresDisplayNamePrefix(t *testing.T) {
	err := validatePortableServerDeclaration("worker", map[string]any{
		"app": map[string]any{
			"win32": map[string]any{
				"presence": "executable",
				"location": "C:/TESTONLY/x.exe",
				"version":  map[string]any{"kind": "uninstall_registry"},
			},
		},
		"requires": map[string]any{"app": true, "min_version": "1.0"},
	})
	if err == nil || !strings.Contains(err.Error(), "display_name_prefix is required for uninstall_registry") {
		t.Fatalf("want display_name_prefix error, got %v", err)
	}
}

func TestPEResourceKindOnlyValidUnderWin32(t *testing.T) {
	err := validatePortableServerDeclaration("worker", map[string]any{
		"app": map[string]any{
			"linux": map[string]any{
				"presence": "executable",
				"location": "/usr/bin/TESTONLY",
				"version":  map[string]any{"kind": "pe_resource"},
			},
		},
		"requires": map[string]any{"app": true, "min_version": "1.0"},
	})
	if err == nil || !strings.Contains(err.Error(), `version.kind "pe_resource" is only valid under app.win32`) {
		t.Fatalf("want pe under linux fail, got %v", err)
	}
}
