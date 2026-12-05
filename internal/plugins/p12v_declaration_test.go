package plugins

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocationIsRootedParity(t *testing.T) {
	cases := []struct {
		loc, osf string
		want     bool
	}{
		{"/Applications/Thing.app", "darwin", true},
		{"~/Thing.app", "darwin", true},
		{"$HOME/Thing.app", "linux", true},
		{"%LOCALAPPDATA%/Thing", "win32", true},
		{"C:/x/y.exe", "win32", true},
		{`D:\a\b.exe`, "win32", true},
		{"../Up/Thing.app", "darwin", false},
		{"Relative/Thing.app", "darwin", false},
		{"https://example.test/Thing.app", "darwin", false},
		{"Thing/thing.exe", "win32", false},
		{"/Applications/Thing */**/Thing.app", "darwin", true}, // rooted but ** rejected separately
	}
	for _, c := range cases {
		if got := locationIsRooted(c.loc, c.osf); got != c.want {
			t.Fatalf("%q on %s: got %v want %v", c.loc, c.osf, got, c.want)
		}
	}
}

func TestLocationRejectsDoubleStar(t *testing.T) {
	err := validatePortableServerDeclaration("worker", map[string]any{
		"app": map[string]any{
			"darwin": map[string]any{
				"presence": "bundle",
				"location": "/Applications/Thing */**/Thing.app",
			},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "must be absolute") {
		t.Fatalf("want ** reject, got %v", err)
	}
}

func TestLocationRelativeRejected(t *testing.T) {
	for _, loc := range []string{"../Up/Thing.app", "Relative/Thing.app", "https://example.test/x"} {
		err := validatePortableServerDeclaration("worker", map[string]any{
			"app": map[string]any{
				"darwin": map[string]any{"presence": "bundle", "location": loc},
			},
		})
		if err == nil || !strings.Contains(err.Error(), "must be absolute") {
			t.Fatalf("loc %q: %v", loc, err)
		}
	}
}

func TestLivenessPathMustBeRooted(t *testing.T) {
	for _, path := range []string{"../secrets/server.json", "relative/server.json", "http://evil.test/server.json"} {
		err := validatePortableServerDeclaration("worker", map[string]any{
			"app": map[string]any{
				"win32": map[string]any{
					"presence": "executable",
					"location": "C:/TESTONLY/x.exe",
					"liveness": map[string]any{"kind": "server_json", "path": path},
				},
			},
		})
		if err == nil || !strings.Contains(err.Error(), "liveness.path") {
			t.Fatalf("path %q: %v", path, err)
		}
	}
}

func TestLivenessPathRequiredForServerJSON(t *testing.T) {
	err := validatePortableServerDeclaration("worker", map[string]any{
		"app": map[string]any{
			"linux": map[string]any{
				"presence": "executable",
				"location": "/usr/bin/TESTONLY",
				"liveness": map[string]any{"kind": "server_json"},
			},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "liveness.path is required for server_json") {
		t.Fatalf("got %v", err)
	}
}

func TestEndpointPathMustBePlain(t *testing.T) {
	bad := []string{
		"@attacker.example/", "mcp", "http://evil.test/x", "/mcp?token=1",
		"/mcp#frag", "/mcp x", " /mcp", "/a/../../b", "/..",
	}
	for _, epath := range bad {
		err := validatePortableServerDeclaration("worker", map[string]any{
			"app": map[string]any{
				"win32": map[string]any{
					"presence": "executable",
					"location": "C:/TESTONLY/x.exe",
					"liveness": map[string]any{
						"kind": "server_json", "path": "%LOCALAPPDATA%/TESTONLY/server.json",
						"endpoint_path": epath,
					},
				},
			},
		})
		if err == nil || !strings.Contains(err.Error(), "endpoint_path") {
			t.Fatalf("epath %q: %v", epath, err)
		}
	}
}

func TestEndpointPathEmptyDefaultsOK(t *testing.T) {
	err := validatePortableServerDeclaration("worker", map[string]any{
		"app": map[string]any{
			"win32": map[string]any{
				"presence": "executable",
				"location": "C:/TESTONLY/x.exe",
				"liveness": map[string]any{
					"kind": "server_json", "path": "%LOCALAPPDATA%/TESTONLY/server.json",
					"endpoint_path": "",
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestEndpointPathPlainAccepted(t *testing.T) {
	for _, epath := range []string{"/mcp", "/rpc/v1", "/a/b-c_d.e~f"} {
		err := validatePortableServerDeclaration("worker", map[string]any{
			"app": map[string]any{
				"linux": map[string]any{
					"presence": "executable",
					"location": "/usr/bin/TESTONLY",
					"liveness": map[string]any{
						"kind": "server_json", "path": "/var/TESTONLY/server.json",
						"endpoint_path": epath,
					},
				},
			},
		})
		if err != nil {
			t.Fatalf("%s: %v", epath, err)
		}
	}
}

func TestLivenessKeyNamesMustBeIdentifiers(t *testing.T) {
	for _, key := range []string{"pid_key", "url_key", "token_key"} {
		live := map[string]any{"kind": "server_json", "path": "%LOCALAPPDATA%/TESTONLY/server.json", key: "a b\"c"}
		err := validatePortableServerDeclaration("worker", map[string]any{
			"app": map[string]any{
				"win32": map[string]any{
					"presence": "executable",
					"location": "C:/TESTONLY/x.exe",
					"liveness": live,
				},
			},
		})
		if err == nil || !strings.Contains(err.Error(), key) {
			t.Fatalf("%s: %v", key, err)
		}
	}
}

func TestLocationKindMappingGates(t *testing.T) {
	cases := []struct {
		name string
		app  map[string]any
		want string
	}{
		{
			"empty list",
			map[string]any{"linux": map[string]any{"presence": "executable", "location": []any{}}},
			"location is required",
		},
		{
			"bad kind",
			map[string]any{"linux": map[string]any{"presence": "executable", "location": []any{
				map[string]any{"kind": "registry", "name": "thing"},
			}}},
			"must be a path or a mapping with kind one of",
		},
		{
			"app_bundle on linux",
			map[string]any{"linux": map[string]any{"presence": "executable", "location": []any{
				map[string]any{"kind": "app_bundle", "name": "Thing.app"},
			}}},
			"only valid under app.darwin",
		},
		{
			"command needs executable",
			map[string]any{"darwin": map[string]any{"presence": "bundle", "location": []any{
				map[string]any{"kind": "command", "name": "thing"},
			}}},
			"needs app.darwin.presence executable",
		},
		{
			"snap bare name",
			map[string]any{"linux": map[string]any{"presence": "executable", "location": []any{
				map[string]any{"kind": "snap", "name": "../thing"},
			}}},
			"location[0].name must be a bare name",
		},
		{
			"uninstall needs file",
			map[string]any{"win32": map[string]any{"presence": "executable", "location": []any{
				map[string]any{"kind": "uninstall_registry", "display_name_prefix": "TESTONLY-Thing"},
			}}},
			"location[0].file must be a relative path",
		},
	}
	for _, c := range cases {
		err := validatePortableServerDeclaration("worker", map[string]any{"app": c.app})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: want %q in %v", c.name, c.want, err)
		}
	}
}

func TestUnknownOSKeysRejected(t *testing.T) {
	err := validatePortableServerDeclaration("worker", map[string]any{
		"app": map[string]any{
			"freebsd": map[string]any{"presence": "executable", "location": "/x"},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "unknown OS keys") {
		t.Fatalf("got %v", err)
	}
}

func TestListLocationAvailabilityPicksFirstPresent(t *testing.T) {
	root := t.TempDir()
	missing := filepath.Join(root, "TESTONLY-missing")
	present := filepath.Join(root, "TESTONLY-present")
	if err := os.WriteFile(present, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	raw := map[string]any{
		"app": map[string]any{
			"linux": map[string]any{
				"presence": "executable",
				"location": []any{missing, present},
			},
		},
		"requires": map[string]any{"app": true},
	}
	got := availabilityFor(raw, "linux")
	if got.state != "available" || filepath.Base(got.path) != "TESTONLY-present" {
		t.Fatalf("got %+v", got)
	}
}
