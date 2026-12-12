package cli

import (
	"archive/zip"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

// Official pm.packages.Chromium pin (v0.23.6 lock / packages.py).
const (
	chromiumRevision         = "1254"
	chromiumBrowserVersion   = "158.0.8127.88"
	chromiumVersion          = chromiumRevision + "+" + chromiumBrowserVersion
	chromiumEntryName        = "chromium-" + chromiumRevision
	installationCompleteName = "INSTALLATION_COMPLETE"
	chromiumCDN              = "https://cdn.playwright.dev"
)

// InstallError is official pm.package.InstallError typography:
// "{package}: {cause} — {remedy}" with default remedy
// "retry, or run `hermes pm doctor`".
type InstallError struct {
	Package string
	Cause   string
	Remedy  string
}

func (e *InstallError) Error() string {
	remedy := e.Remedy
	if remedy == "" {
		remedy = "retry, or run `hermes pm doctor`"
	}
	return e.Package + ": " + e.Cause + " — " + remedy
}

// FetchChromium writes the archive at url into dest. Tests replace this
// so unit tests never hit the network or the shared oracle venv.
var FetchChromium = fetchChromiumHTTP

// packageStoreRoot is official pm.paths.store_root for an unstamped Go
// binary: HERMES_RUNTIME_DIR if set, else <hermes-home>/tools.
func packageStoreRoot() string {
	if v := strings.TrimSpace(os.Getenv("HERMES_RUNTIME_DIR")); v != "" {
		return v
	}
	return filepath.Join(home.Dir(), "tools")
}

func chromiumCFTPlatform(target string) string {
	switch target {
	case "linux-x64":
		return "linux64"
	case "linux-arm64":
		return "linux-arm64"
	case "darwin-x64":
		return "mac-x64"
	case "darwin-arm64":
		return "mac-arm64"
	case "win32-x64", "win32-arm64":
		return "win64"
	default:
		return ""
	}
}

func chromiumFetchURL(target string) string {
	plat := chromiumCFTPlatform(target)
	return fmt.Sprintf("%s/builds/cft/%s/%s/chrome-%s.zip", chromiumCDN, chromiumBrowserVersion, plat, plat)
}

func currentChromiumTarget() (target, gap string) {
	if muslBuild() {
		return "", "Playwright/Chrome-for-Testing publishes no musl build"
	}
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "linux/amd64":
		return "linux-x64", ""
	case "linux/arm64":
		if androidBuild() {
			return "", "no Chromium build for Android/Termux"
		}
		return "linux-arm64", ""
	case "darwin/amd64":
		return "darwin-x64", ""
	case "darwin/arm64":
		return "darwin-arm64", ""
	case "windows/amd64":
		return "win32-x64", ""
	case "windows/arm64":
		return "win32-arm64", ""
	default:
		return "", "no Chromium build for this platform"
	}
}

func muslBuild() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	matches, _ := filepath.Glob("/lib/ld-musl-*.so.*")
	if len(matches) > 0 {
		return true
	}
	if _, err := os.Stat("/lib/ld-musl-x86_64.so.1"); err == nil {
		return true
	}
	return false
}

func androidBuild() bool {
	_, err := os.Stat("/system/bin/app_process")
	return err == nil
}

func chromeBinaryNames(target string) []string {
	if strings.HasPrefix(target, "win32") {
		return []string{"chrome.exe"}
	}
	return []string{"chrome", "chromium", "Google Chrome for Testing", "Chromium"}
}

func findChromeBinary(entry, target string) string {
	want := map[string]struct{}{}
	for _, n := range chromeBinaryNames(target) {
		want[n] = struct{}{}
	}
	var found string
	_ = filepath.Walk(entry, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return nil
		}
		if _, ok := want[info.Name()]; ok {
			found = path
			return io.EOF
		}
		return nil
	})
	return found
}

func verifyChromiumEntry(entry, target string) error {
	marker := filepath.Join(entry, installationCompleteName)
	if st, err := os.Stat(marker); err != nil || st.IsDir() {
		return fmt.Errorf("INSTALLATION_COMPLETE missing under %s", entry)
	}
	if findChromeBinary(entry, target) == "" {
		return fmt.Errorf("Chromium executable missing under %s", entry)
	}
	return nil
}

// EnsureChromium is official pm.ensure("chromium", explicit=True): idempotent
// if the pinned entry already verifies, otherwise fetch+stage under the
// isolated store root. Callers must set HERMES_HOME (tests do via p9aHome).
func EnsureChromium() error {
	target, gap := currentChromiumTarget()
	if gap != "" {
		return &InstallError{Package: "chromium", Cause: gap, Remedy: "select a compatible package"}
	}
	store := packageStoreRoot()
	entry := filepath.Join(store, chromiumEntryName)
	if err := verifyChromiumEntry(entry, target); err == nil {
		return nil
	}
	if err := os.MkdirAll(store, 0o755); err != nil {
		return &InstallError{Package: "chromium", Cause: err.Error()}
	}
	tmp, err := os.MkdirTemp(store, "chromium-stage-*")
	if err != nil {
		return &InstallError{Package: "chromium", Cause: err.Error()}
	}
	defer os.RemoveAll(tmp)
	zipPath := filepath.Join(tmp, "chrome.zip")
	if err := FetchChromium(chromiumFetchURL(target), zipPath); err != nil {
		return &InstallError{Package: "chromium", Cause: err.Error()}
	}
	staged := filepath.Join(tmp, "staged")
	if err := os.MkdirAll(staged, 0o755); err != nil {
		return &InstallError{Package: "chromium", Cause: err.Error()}
	}
	if err := unzipTo(zipPath, staged); err != nil {
		return &InstallError{Package: "chromium", Cause: err.Error()}
	}
	if err := os.WriteFile(filepath.Join(staged, installationCompleteName), []byte(""), 0o644); err != nil {
		return &InstallError{Package: "chromium", Cause: err.Error()}
	}
	if err := verifyChromiumEntry(staged, target); err != nil {
		return &InstallError{Package: "chromium", Cause: err.Error()}
	}
	_ = os.RemoveAll(entry)
	if err := os.Rename(staged, entry); err != nil {
		return &InstallError{Package: "chromium", Cause: err.Error()}
	}
	return nil
}

func unzipTo(zipPath, dest string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()
	destAbs, err := filepath.Abs(dest)
	if err != nil {
		return err
	}
	for _, f := range r.File {
		name := filepath.Clean(f.Name)
		if name == "." {
			continue
		}
		out := filepath.Join(dest, name)
		outAbs, err := filepath.Abs(out)
		if err != nil {
			return err
		}
		if !strings.HasPrefix(outAbs, destAbs+string(os.PathSeparator)) && outAbs != destAbs {
			return fmt.Errorf("refusing zip path %q", f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(out, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		func() {
			defer rc.Close()
			w, e := os.OpenFile(out, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, f.Mode())
			if e != nil {
				err = e
				return
			}
			defer w.Close()
			_, err = io.Copy(w, rc)
		}()
		if err != nil {
			return err
		}
	}
	return nil
}

func fetchChromiumHTTP(url, dest string) error {
	client := &http.Client{Timeout: 15 * time.Minute}
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download failed: %s", resp.Status)
	}
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(f, resp.Body)
	return err
}
