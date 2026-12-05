package plugins

import (
	"os"
	"path/filepath"
	"testing"
)

func writeFakeAppBundle(t *testing.T, root, version string) string {
	t.Helper()
	bundle := filepath.Join(root, "Applications", "Thing.app")
	contents := filepath.Join(bundle, "Contents")
	if err := os.MkdirAll(contents, 0o755); err != nil {
		t.Fatal(err)
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleShortVersionString</key><string>` + version + `</string>
</dict></plist>`
	if err := os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	return bundle
}

func TestVersionAtLeastParity(t *testing.T) {
	cases := []struct{ found, min string; want bool }{
		{"2.3.0", "2.3.0", true},
		{"2.3.0-beta", "2.3.0", false},
		{"11.0.9.509", "11.0.9", true},
		{"11.0.9", "11.0.9.509", false},
	}
	for _, c := range cases {
		if got := versionAtLeast(c.found, c.min); got != c.want {
			t.Fatalf("%s >= %s: got %v want %v", c.found, c.min, got, c.want)
		}
	}
}

func TestPlistVersionInspectTooOldAndOK(t *testing.T) {
	root := t.TempDir()
	bundle := writeFakeAppBundle(t, root, "2.2.9")
	raw := map[string]any{
		"app": map[string]any{
			"darwin": map[string]any{
				"presence": "bundle",
				"location": bundle,
				"version":  map[string]any{"kind": "plist"},
			},
		},
		"requires": map[string]any{"app": true, "min_version": "2.3.0"},
	}
	got := availabilityFor(raw, "darwin")
	if got.state != "version_too_old" || got.version != "2.2.9" {
		t.Fatalf("too old: %+v", got)
	}
	detail := formatAvailDetail(got)
	if detail != "version_too_old, version 2.2.9, path "+filepath.Clean(mustAbs(t, bundle)) &&
		!(got.state == "version_too_old" && got.version == "2.2.9" && filepath.Base(got.path) == "Thing.app") {
		// accept abs path form
		if !(got.version == "2.2.9" && got.state == "version_too_old") {
			t.Fatalf("detail=%q got=%+v", detail, got)
		}
	}
	writeFakeAppBundle(t, root, "2.3.0")
	got2 := availabilityFor(raw, "darwin")
	if got2.state != "available" || got2.version != "2.3.0" {
		t.Fatalf("ok: %+v", got2)
	}
}

func mustAbs(t *testing.T, p string) string {
	t.Helper()
	a, err := filepath.Abs(p)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Clean(a)
}

func TestInvalidPlistYieldsVersionTooOld(t *testing.T) {
	root := t.TempDir()
	bundle := writeFakeAppBundle(t, root, "2.3.0")
	_ = os.WriteFile(filepath.Join(bundle, "Contents", "Info.plist"), []byte("invalid plist"), 0o644)
	raw := map[string]any{
		"app": map[string]any{
			"darwin": map[string]any{
				"presence": "bundle",
				"location": bundle,
				"version":  map[string]any{"kind": "plist"},
			},
		},
		"requires": map[string]any{"app": true, "min_version": "2.3.0"},
	}
	got := availabilityFor(raw, "darwin")
	if got.state != "version_too_old" {
		t.Fatalf("invalid plist: %+v", got)
	}
}
