// Package computeruse contains the driver selection and session logic shared
// by the computer-use CLI and the model-facing tool.
package computeruse

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/botdesktop"
	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

// DriverVersion is the pinned cua-driver version installed by the CLI.
const DriverVersion = "0.52.0"

type Settings struct {
	PermissionMode      string
	CapabilityManifest  string
	AllowUnsignedDriver bool
	NoOverlay           bool
	Telemetry           bool
	NativeWayland       bool
	AXMaxElements       int
	MaxImageDimension   int
	CaptureAfterMode    string
}

func LoadSettings(profileHome string) Settings {
	if strings.TrimSpace(profileHome) == "" {
		profileHome = home.Dir()
	}
	cfg, err := config.Load(filepath.Join(profileHome, "config.yaml"))
	if err != nil || cfg == nil {
		cfg = config.Defaults()
	}
	readString := func(key, fallback string) string {
		if value, ok := config.GetNested(cfg, []string{"computer_use", key}); ok {
			if text, ok := value.(string); ok && strings.TrimSpace(text) != "" {
				return strings.TrimSpace(text)
			}
		}
		return fallback
	}
	readBool := func(key string, fallback bool) bool {
		value, ok := config.GetNested(cfg, []string{"computer_use", key})
		if !ok || value == nil {
			return fallback
		}
		if b, ok := value.(bool); ok {
			return b
		}
		return fallback
	}
	readInt := func(key string, fallback int) int {
		value, ok := config.GetNested(cfg, []string{"computer_use", key})
		if !ok || value == nil {
			return fallback
		}
		switch n := value.(type) {
		case int64:
			return int(n)
		case float64:
			return int(n)
		case string:
			if parsed, err := strconv.Atoi(strings.TrimSpace(n)); err == nil {
				return parsed
			}
		}
		return fallback
	}
	mode := strings.ToLower(readString("permission_mode", "standard"))
	if mode != "bounded" {
		mode = "standard"
	}
	noOverlay := runtime.GOOS == "darwin"
	if runtime.GOOS == "linux" {
		noOverlay = os.Getenv("DISPLAY") == "" || os.Getenv("XDG_SESSION_TYPE") != "wayland" && os.Getenv("WAYLAND_DISPLAY") == ""
	}
	if value, ok := config.GetNested(cfg, []string{"computer_use", "no_overlay"}); ok && value != nil {
		if b, ok := value.(bool); ok {
			noOverlay = b
		}
	}
	captureMode := strings.ToLower(readString("capture_after_mode", "som"))
	if captureMode != "vision" && captureMode != "ax" {
		captureMode = "som"
	}
	return Settings{
		PermissionMode:      mode,
		CapabilityManifest:  readString("capability_manifest", ""),
		AllowUnsignedDriver: readBool("allow_unsigned_driver", false),
		NoOverlay:           noOverlay,
		Telemetry:           readBool("cua_telemetry", false),
		NativeWayland:       readBool("native_wayland", false),
		AXMaxElements:       max(0, readInt("ax_max_elements", 200)),
		MaxImageDimension:   readInt("max_image_dimension", 1456),
		CaptureAfterMode:    captureMode,
	}
}

func PackageStoreRoot(profileHome string) string {
	if root := strings.TrimSpace(os.Getenv("HERMES_RUNTIME_DIR")); root != "" {
		return root
	}
	if strings.TrimSpace(profileHome) == "" {
		profileHome = home.Dir()
	}
	return filepath.Join(profileHome, "tools")
}

func DriverExecutable(dir string) string {
	return DriverExecutableForPlatform(runtime.GOOS, dir)
}

// DriverExecutableForPlatform keeps the CLI's host simulation hooks aligned
// with the runtime resolver while using one executable layout definition.
func DriverExecutableForPlatform(platform, dir string) string {
	if platform == "darwin" {
		return filepath.Join(dir, "CuaDriver.app", "Contents", "MacOS", "cua-driver")
	}
	if platform == "windows" {
		return filepath.Join(dir, "cua-driver.exe")
	}
	return filepath.Join(dir, "cua-driver")
}

// ResolveDriver reads the same override and PM locations as the CLI without
// installing or changing an externally managed override.
func ResolveDriver(profileHome string) string {
	if override := strings.TrimSpace(os.Getenv("HERMES_CUA_DRIVER_CMD")); override != "" {
		if override == "~" || strings.HasPrefix(override, "~/") {
			if userHome, err := os.UserHomeDir(); err == nil {
				override = filepath.Join(userHome, strings.TrimPrefix(override, "~"))
			}
		}
		if path, err := exec.LookPath(override); err == nil {
			return path
		}
		return ""
	}
	for _, dir := range []string{
		filepath.Join(PackageStoreRoot(profileHome), "cua-driver-"+DriverVersion),
		filepath.Join(profileHome, "tools", "packages", "current", "cua-driver"),
	} {
		if path, err := exec.LookPath(DriverExecutable(dir)); err == nil {
			return path
		}
	}
	return ""
}

// DriverChildEnv starts from the scrubbed subprocess environment and overlays
// the verified per-profile Bot Desktop. Provider secrets never reach the
// third-party driver.
func DriverChildEnv(profileHome string, settings Settings) map[string]string {
	base := proc.EnvironMap()
	base["HERMES_HOME"] = profileHome
	env := proc.HermesSubprocessEnv(base, false)
	if desktop := botdesktop.New(profileHome); desktop.PublishedDisplay() != "" {
		for key, value := range desktop.PublishedEnv() {
			env[key] = value
		}
	}
	if !settings.Telemetry {
		env["CUA_DRIVER_RS_TELEMETRY_ENABLED"] = "0"
	}
	if runtime.GOOS == "linux" && env["WAYLAND_DISPLAY"] != "" && settings.NativeWayland {
		env["CUA_DRIVER_RS_ENABLE_WAYLAND"] = "1"
	}
	return env
}

type Runner func(timeout time.Duration, path string, args ...string) (string, int)

// RunDriverWithEnv runs a quiet driver probe with the exact child environment
// selected for the current computer-use session.
func RunDriverWithEnv(timeout time.Duration, path string, env map[string]string, args ...string) (string, int) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	result := proc.Run(ctx, proc.Cmd{Argv: append([]string{path}, args...), Env: proc.EnvList(env), Timeout: timeout, MaxOutput: 2 << 20})
	if result.Err != nil {
		return "", 2
	}
	if result.TimedOut {
		return string(result.Stdout), 124
	}
	return string(result.Stdout) + string(result.Stderr), result.ExitCode
}

// RunDriver is the shared quiet probe runner. An empty stdin prevents older
// drivers from waiting forever on an unknown verb.
func RunDriver(timeout time.Duration, path string, args ...string) (string, int) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	result := proc.Run(ctx, proc.Cmd{Argv: append([]string{path}, args...), Env: proc.EnvList(DriverChildEnv(home.Dir(), LoadSettings(home.Dir()))), Timeout: timeout, MaxOutput: 2 << 20})
	if result.Err != nil {
		return "", 2
	}
	if result.TimedOut {
		return string(result.Stdout), 124
	}
	return string(result.Stdout) + string(result.Stderr), result.ExitCode
}

type Manifest struct {
	Version    string `json:"binary_version"`
	Invocation struct {
		Command string   `json:"command"`
		Args    []string `json:"args"`
	} `json:"mcp_invocation"`
	Subcommands []struct {
		Name string `json:"name"`
		Args []struct {
			Name string `json:"name"`
		} `json:"args"`
	} `json:"subcommands"`
}

var semanticVersion = regexp.MustCompile(`^v?([0-9]+)\.([0-9]+)\.([0-9]+)(?:[-+].*)?$`)

// Contract validates the pinned driver's manifest using the shared runtime
// contract. It returns the version and an actionable repair reason.
func Contract(path string, run Runner) (version, reason string) {
	if strings.TrimSpace(path) == "" {
		return "", "cua-driver is not installed"
	}
	if run == nil {
		run = RunDriver
	}
	out, code := run(5*time.Second, path, "manifest")
	if code != 0 {
		return "", "manifest command failed"
	}
	var manifest Manifest
	if json.Unmarshal([]byte(out), &manifest) != nil {
		return "", "driver manifest is missing or invalid"
	}
	version = strings.TrimSpace(manifest.Version)
	match := semanticVersion.FindStringSubmatch(version)
	if len(match) == 0 {
		return version, "driver manifest does not report a semantic version"
	}
	major, _ := strconv.Atoi(match[1])
	minor, _ := strconv.Atoi(match[2])
	if major == 0 && minor < 20 {
		return version, "Hermes computer use requires cua-driver 0.20.0 or newer"
	}
	if manifest.Invocation.Args == nil {
		return version, "driver manifest does not provide an MCP launch command"
	}
	available := map[string]bool{}
	for _, command := range manifest.Subcommands {
		for _, arg := range command.Args {
			available[command.Name+" "+arg.Name] = true
		}
	}
	missing := []string{}
	for _, required := range []string{"mcp --grant", "mcp --socket", "serve --approve-capability-manifest", "serve --capability-manifest", "serve --embedded", "serve --permission-mode", "serve --socket", "stop --socket"} {
		if !available[required] {
			missing = append(missing, required)
		}
	}
	if len(missing) > 0 {
		return version, "driver manifest is missing: " + strings.Join(missing, ", ")
	}
	return version, ""
}

// MCPInvocation asks the driver for its launch command and appends the
// supported overlay flag. Older drivers retain the mcp fallback.
func MCPInvocation(path string, settings Settings, run Runner) (string, []string) {
	if run == nil {
		run = RunDriver
	}
	args := []string{"mcp"}
	command := path
	if out, code := run(6*time.Second, path, "manifest"); code == 0 {
		var manifest struct {
			Invocation struct {
				Command string   `json:"command"`
				Args    []string `json:"args"`
			} `json:"mcp_invocation"`
		}
		if json.Unmarshal([]byte(out), &manifest) == nil && manifest.Invocation.Args != nil {
			args = manifest.Invocation.Args
			candidate := strings.TrimSpace(manifest.Invocation.Command)
			if strings.ContainsAny(candidate, `/\`) {
				command = candidate
			}
		}
	}
	if settings.NoOverlay {
		if help, _ := run(3*time.Second, command, "--help"); strings.Contains(help, "--no-overlay") {
			args = append(args, "--no-overlay")
		}
	}
	return command, args
}

// SignedApp verifies the signed macOS application before a private daemon or
// MCP server is allowed to run under its accessibility identity.
func SignedApp(path string, run Runner, allowUnsigned bool) error {
	return SignedAppForPlatform(runtime.GOOS, path, run, allowUnsigned)
}

// SignedAppForPlatform lets the installer verify a selected target before
// publishing it and keeps host-simulation tests on the same validation path.
func SignedAppForPlatform(platform, path string, run Runner, allowUnsigned bool) error {
	if platform != "darwin" {
		return nil
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	head, ok := strings.CutSuffix(resolved, ".app/Contents/MacOS/cua-driver")
	if !ok {
		return errors.New("macOS computer use requires the signed CuaDriver.app, not a bare binary")
	}
	app := head + ".app"
	if run == nil {
		run = RunDriver
	}
	if _, code := run(15*time.Second, "/usr/bin/codesign", "--verify", "--strict", app); code != 0 {
		return fmt.Errorf("CuaDriver.app failed signature verification")
	}
	out, code := run(15*time.Second, "/usr/bin/codesign", "-dv", app)
	fields := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if key, value, ok := strings.Cut(line, "="); ok {
			fields[strings.TrimSpace(key)] = strings.TrimSpace(value)
		}
	}
	if code != 0 || fields["Identifier"] != "com.trycua.driver" {
		return errors.New("unexpected CuaDriver.app signing identity")
	}
	team := fields["TeamIdentifier"]
	if team == "4YEC26S9KF" || team == "YCK386LBJ7" || allowUnsigned && (team == "" || team == "not set") {
		return nil
	}
	return errors.New("unexpected CuaDriver.app signing team")
}
