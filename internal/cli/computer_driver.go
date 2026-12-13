package cli

import (
	"archive/tar"
	"compress/gzip"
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
	"runtime"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/computeruse"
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

// cuaEnv keeps the historical CLI test hook while sharing the scrubbed
// driver environment with the computer_use tool.
func cuaEnv() []string {
	env := computeruse.DriverChildEnv(home.Dir(), computeruse.LoadSettings(home.Dir()))
	out := make([]string, 0, len(env))
	for key, value := range env {
		out = append(out, key+"="+value)
	}
	return out
}

func runCUA(timeout time.Duration, path string, args ...string) (string, int) {
	return computeruse.RunDriver(timeout, path, args...)
}

func cuaPinnedDir() string {
	var pin cuaPin
	_ = json.Unmarshal(computerDriverPin, &pin)
	return filepath.Join(packageStoreRoot(), "cua-driver-"+pin.Version)
}

func cuaExecutable(dir string) string {
	return computeruse.DriverExecutableForPlatform(cuaPlatform, dir)
}

func resolveCUA() string {
	return computeruse.ResolveDriver(home.Dir())
}

func cuaContract(binary string) (version, reason string) {
	return computeruse.Contract(binary, cuaRun)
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
	if err := computeruse.SignedAppForPlatform(cuaPlatform, binary, cuaRun, false); err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(binary)
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(resolved, "/Contents/MacOS/cua-driver"), nil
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
