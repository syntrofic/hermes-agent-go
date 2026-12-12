package cli

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

// Pin from pm/lock.json in the same checkout as the CLI oracle. Neither
// install nor --upgrade consults a latest-release API.
//
//go:embed computer_driver_pin.json
var computerDriverPin []byte

type cuaArtifact struct{ URL, SHA256 string }
type cuaPin struct {
	Version   string
	Artifacts map[string]cuaArtifact
}

var cuaPlatform = runtime.GOOS
var cuaRun = runCUA
var cuaFetch = downloadCUA

func cuaEnv() []string {
	env := []string{"CUA_DRIVER_RS_TELEMETRY_ENABLED=0"}
	for _, k := range []string{"HOME", "USER", "LANG", "PATH", "TERM", "TMPDIR", "DISPLAY", "XAUTHORITY", "WAYLAND_DISPLAY", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS"} {
		if value, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+value)
		}
	}
	return env
}

func runCUA(timeout time.Duration, path string, args ...string) (string, int) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = cuaEnv()
	data, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return "", 124
	}
	if err != nil {
		var ex *exec.ExitError
		if errors.As(err, &ex) {
			return string(data), ex.ExitCode()
		}
		return "", 2
	}
	return string(data), 0
}

func cuaPinnedDir() string {
	var pin cuaPin
	_ = json.Unmarshal(computerDriverPin, &pin)
	return filepath.Join(packageStoreRoot(), "cua-driver-"+pin.Version)
}

func cuaExecutable(dir string) string {
	if cuaPlatform == "darwin" {
		return filepath.Join(dir, "CuaDriver.app", "Contents", "MacOS", "cua-driver")
	}
	return filepath.Join(dir, "cua-driver")
}

func resolveCUA() string {
	if override := strings.TrimSpace(os.Getenv("HERMES_CUA_DRIVER_CMD")); override != "" {
		if strings.HasPrefix(override, "~/") {
			if u, err := os.UserHomeDir(); err == nil {
				override = filepath.Join(u, override[2:])
			}
		}
		path, err := exec.LookPath(override)
		if err == nil {
			return path
		}
		return ""
	}
	for _, root := range []string{cuaPinnedDir(), filepath.Join(home.DefaultRoot(), "tools", "packages", "current", "cua-driver")} {
		if path, err := exec.LookPath(cuaExecutable(root)); err == nil {
			return path
		}
	}
	return ""
}

func cuaContract(binary string) (version, reason string) {
	out, rc := cuaRun(5*time.Second, binary, "manifest")
	if rc != 0 {
		return "", "manifest command failed"
	}
	var data struct {
		Version     string                  `json:"binary_version"`
		Invocation  struct{ Args []string } `json:"mcp_invocation"`
		Subcommands []struct {
			Name string
			Args []struct{ Name string }
		}
	}
	if json.Unmarshal([]byte(out), &data) != nil {
		return "", "driver manifest is missing or invalid"
	}
	version = strings.TrimSpace(data.Version)
	match := regexp.MustCompile(`^v?([0-9]+)\.([0-9]+)\.([0-9]+)(?:[-+].*)?$`).FindStringSubmatch(version)
	if len(match) == 0 {
		return version, "driver manifest does not report a semantic version"
	}
	major, _ := strconv.Atoi(match[1])
	minor, _ := strconv.Atoi(match[2])
	if major == 0 && minor < 20 {
		return version, "Hermes computer use requires cua-driver 0.20.0 or newer"
	}
	if data.Invocation.Args == nil {
		return version, "driver manifest does not provide an MCP launch command"
	}
	available := map[string]bool{}
	for _, cmd := range data.Subcommands {
		for _, arg := range cmd.Args {
			available[cmd.Name+" "+arg.Name] = true
		}
	}
	var missing []string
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

func downloadCUA(endpoint string, w io.Writer) error {
	client := http.Client{Timeout: 3 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || len(via) > 5 {
			return errors.New("invalid package redirect")
		}
		return nil
	}}
	resp, err := client.Get(endpoint)
	if err != nil {
		return errors.New("cua-driver archive unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("cua-driver archive HTTP %d", resp.StatusCode)
	}
	const limit = 512 << 20
	count, err := io.Copy(w, io.LimitReader(resp.Body, limit+1))
	if count > limit {
		return errors.New("cua-driver archive exceeds size limit")
	}
	return err
}

// The package is extracted under an owner-only staging directory after
// verification. Refuse special files, aliases, and paths outside that root.
func extractCUA(r io.Reader, dir string) error {
	z, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	defer z.Close()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	tr := tar.NewReader(z)
	budget := int64(1 << 30)
	for n := 0; n < 20000; n++ {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name := filepath.Clean(h.Name)
		if !filepath.IsLocal(name) || h.Size < 0 || h.Size > budget {
			return errors.New("invalid cua-driver archive entry")
		}
		budget -= h.Size
		switch h.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(name, 0700); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := root.MkdirAll(filepath.Dir(name), 0700); err != nil {
				return err
			}
			mode := os.FileMode(0600)
			if h.Mode&0111 != 0 {
				mode = 0700
			}
			file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
			if err != nil {
				return err
			}
			_, writeErr := io.CopyN(file, tr, h.Size)
			closeErr := file.Close()
			if writeErr != nil {
				return writeErr
			}
			if closeErr != nil {
				return closeErr
			}
		default:
			return errors.New("unsupported cua-driver archive entry")
		}
	}
	return errors.New("too many cua-driver archive entries")
}

func cuaSignedApp(binary string) (string, error) {
	resolved, err := filepath.EvalSymlinks(binary)
	if err != nil {
		return "", err
	}
	head, ok := strings.CutSuffix(resolved, ".app/Contents/MacOS/cua-driver")
	if !ok {
		return "", errors.New("macOS computer use requires the signed CuaDriver.app, not a bare binary.")
	}
	app := head + ".app"
	if _, rc := cuaRun(15*time.Second, "/usr/bin/codesign", "--verify", "--strict", app); rc != 0 {
		return "", errors.New("CuaDriver.app failed signature verification")
	}
	output, rc := cuaRun(15*time.Second, "/usr/bin/codesign", "-dv", app)
	fields := strings.Split(output, "\n")
	if rc != 0 || !slices.Contains(fields, "Identifier=com.trycua.driver") || !(slices.Contains(fields, "TeamIdentifier=4YEC26S9KF") || slices.Contains(fields, "TeamIdentifier=YCK386LBJ7")) {
		return "", errors.New("unexpected CuaDriver.app signing identity")
	}
	return app, nil
}

func installCUAArtifact(artifact cuaArtifact, dest string) error {
	root := filepath.Dir(dest)
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(root, ".cua-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	archive, err := os.CreateTemp(root, ".cua-archive-*")
	if err != nil {
		return err
	}
	defer os.Remove(archive.Name())
	defer archive.Close()
	hash := sha256.New()
	if err = cuaFetch(artifact.URL, io.MultiWriter(hash, archive)); err != nil {
		return err
	}
	if hex.EncodeToString(hash.Sum(nil)) != artifact.SHA256 {
		return errors.New("cua-driver archive checksum mismatch")
	}
	if _, err = archive.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err = extractCUA(archive, stage); err != nil {
		return err
	}
	payload := stage
	if entries, _ := os.ReadDir(stage); len(entries) == 1 && entries[0].IsDir() && entries[0].Name() != "CuaDriver.app" {
		payload = filepath.Join(stage, entries[0].Name())
	}
	binary := cuaExecutable(payload)
	if _, err := exec.LookPath(binary); err != nil {
		return errors.New("PM did not select a usable cua-driver executable")
	}
	if cuaPlatform == "darwin" {
		if _, err := cuaSignedApp(binary); err != nil {
			return err
		}
	}
	if _, reason := cuaContract(binary); reason != "" {
		return errors.New(reason)
	}
	// Do not replace an unrecognized installation. The PM pin has a versioned directory.
	if _, err := os.Lstat(dest); err == nil {
		return errors.New("cua-driver destination already exists; move the damaged installation aside before retrying")
	}
	return os.Rename(payload, dest)
}

func cmdCUAInstall(c *Ctx) int {
	override := strings.TrimSpace(os.Getenv("HERMES_CUA_DRIVER_CMD"))
	path := resolveCUA()
	if override != "" && path == "" {
		cliPrintWarning(c.Stdout, "    HERMES_CUA_DRIVER_CMD does not resolve to an executable: "+peerDisplay(override))
		cliPrintInfo(c.Stdout, "    Fix or unset the override before running computer-use install.")
		return 1
	}
	if override == "" {
		cliPrintInfo(c.Stdout, "    Preparing the pinned cua-driver with Hermes PM...")
		if path == "" {
			var pin cuaPin
			_ = json.Unmarshal(computerDriverPin, &pin)
			target, _ := currentChromiumTarget()
			artifact, ok := pin.Artifacts[target]
			if !ok {
				return authFailure(c, errors.New("cua-driver is unavailable for this host"))
			}
			if err := installCUAArtifact(artifact, cuaPinnedDir()); err != nil {
				return authFailure(c, err)
			}
			path = resolveCUA()
		}
	}
	if cuaPlatform == "darwin" {
		app, err := cuaSignedApp(path)
		if err != nil {
			return authFailure(c, err)
		}
		const register = "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"
		if _, rc := cuaRun(15*time.Second, register, "-f", app); rc != 0 {
			return authFailure(c, errors.New("cua-driver macOS app registration failed"))
		}
	}
	if _, reason := cuaContract(path); reason != "" {
		cliPrintWarning(c.Stdout, "    cua-driver runtime contract is unusable: "+reason+".")
		return 1
	}
	cliPrintSuccess(c.Stdout, "    cua-driver ready at "+peerDisplay(path))
	return 0
}
