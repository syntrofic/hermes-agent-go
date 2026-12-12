package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func init() { Register("desktop", cmdDesktop) }
func desktopAbsolute(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		if h, e := os.UserHomeDir(); e == nil {
			path = filepath.Join(h, strings.TrimPrefix(path[1:], "/"))
		}
	}
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}
func desktopFile(p string) bool { st, err := os.Stat(p); return err == nil && st.Mode().IsRegular() }
func desktopExecutable(dir string) string {
	pattern := "linux*-unpacked/hermes"
	if runtime.GOOS == "darwin" {
		pattern = "mac*/Hermes.app/Contents/MacOS/Hermes"
	}
	paths, _ := filepath.Glob(filepath.Join(dir, "release", pattern))
	if runtime.GOOS == "linux" {
		extra, _ := filepath.Glob(filepath.Join(dir, "release", "linux*-unpacked/Hermes"))
		paths = append(paths, extra...)
	}
	best, arch := "", runtime.GOARCH
	if arch == "amd64" {
		arch = "x64"
	}
	for _, p := range paths {
		if !desktopFile(p) {
			continue
		}
		if strings.Contains(p, "-"+arch+"/") || strings.Contains(p, "-"+arch+"-") {
			return p
		}
		if best == "" {
			best = p
		}
	}
	return best
}
func desktopOptions(c *Ctx, exe string) ([]string, []string) {
	env := append([]string{}, os.Environ()...)
	set := func(k, v string) { env = append(env, k+"="+v) }
	fallback := func(k, v string) {
		if _, ok := os.LookupEnv(k); !ok && v != "" {
			set(k, v)
		}
	}
	set("HERMES_DESKTOP_CWD", desktopAbsolute(strArg(c, "cwd")))
	if v := strArg(c, "hermes_root"); v != "" {
		set("HERMES_DESKTOP_HERMES_ROOT", desktopAbsolute(v))
	}
	if boolArg(c, "fake_boot") {
		set("HERMES_DESKTOP_BOOT_FAKE", "1")
	}
	if boolArg(c, "ignore_existing") {
		set("HERMES_DESKTOP_IGNORE_EXISTING", "1")
	}
	fallback("HERMES_DESKTOP_HERMES", exe)
	var flags []string
	cfg, err := config.Load(home.ConfigPath())
	if err != nil || cfg == nil {
		return env, flags
	}
	d, _ := cfg.M["desktop"].(*pyval.Map)
	if d == nil {
		return env, flags
	}
	switch v := d.M["electron_flags"].(type) {
	case string:
		flags, _ = proc.ShlexSplit(v)
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				flags = append(flags, s)
			}
		}
	}
	get := func(k string) string { return strings.ToLower(strings.TrimSpace(fmt.Sprint(d.M[k]))) }
	switch get("disable_gpu") {
	case "true", "yes", "1", "on":
		fallback("HERMES_DESKTOP_DISABLE_GPU", "1")
	case "false", "no", "0", "off":
		fallback("HERMES_DESKTOP_DISABLE_GPU", "0")
	}
	if v := get("ozone_platform_hint"); v == "x11" || v == "wayland" {
		fallback("ELECTRON_OZONE_PLATFORM_HINT", v)
	}
	if d.M["renderer_accessibility"] == false {
		fallback("HERMES_DESKTOP_RENDERER_ACCESSIBILITY", "0")
	}
	if v := get("password_store"); runtime.GOOS == "linux" && slices.Contains([]string{"gnome-libsecret", "kwallet", "kwallet5", "kwallet6", "basic"}, v) {
		fallback("HERMES_DESKTOP_PASSWORD_STORE", v)
	}
	return env, flags
}

func buildDesktop(c *Ctx, base string, source bool) int {
	script := filepath.Join(filepath.Dir(base), "scripts", "build_desktop.sh")
	if !desktopFile(script) {
		fmt.Fprintln(c.Stdout, "Desktop GUI source not found at: "+filepath.Join(base, "desktop", "apps", "desktop"))
		return 1
	}
	lock, err := os.OpenFile(filepath.Join(base, ".desktop-build.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		fmt.Fprintln(c.Stdout, "✗ Could not create the desktop build lock: "+err.Error())
		return 1
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		fmt.Fprintln(c.Stdout, "✗ A Hermes update or another desktop dependency install or build is already running.\n  Wait for it to finish, then retry.")
		return 2
	}
	args := []string{script}
	if source {
		args = append(args, "--source")
	}
	cmd := exec.Command("/bin/sh", args...)
	cmd.Stdin = c.Stdin
	cmd.Stdout = c.Stdout
	cmd.Stderr = c.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Fprintln(c.Stdout, "✗ Desktop GUI build failed: "+err.Error())
		return 1
	}
	return 0
}

func cmdDesktop(c *Ctx) int {
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintln(c.Stderr, err)
		return 1
	}
	base := filepath.Dir(exe)
	root := filepath.Join(base, "desktop")
	override := os.Getenv("HERMES_GO_DESKTOP_ROOT")
	if override != "" {
		root = desktopAbsolute(override)
	}
	dir := filepath.Join(root, "apps", "desktop")
	source, skip := boolArg(c, "source"), boolArg(c, "skip_build")
	if boolArg(c, "setup_tcc_identity") || boolArg(c, "install_apparmor_profile") {
		fmt.Fprintln(c.Stderr, "Desktop host identity and AppArmor setup are unavailable in this build.")
		return 1
	}
	dist := filepath.Join(dir, "dist")
	electron := filepath.Join(dir, "node_modules", "electron")
	ready := func() bool {
		if source {
			return desktopFile(filepath.Join(dist, "index.html"))
		}
		return desktopExecutable(dir) != ""
	}
	if !skip && (boolArg(c, "force_build") || !ready()) && override == "" {
		if code := buildDesktop(c, base, source); code != 0 {
			return code
		}
	} else if !desktopFile(filepath.Join(dir, "package.json")) && !ready() {
		fmt.Fprintln(c.Stdout, "Desktop GUI source not found at: "+dir)
		return 1
	}
	packaged := desktopExecutable(dir)
	if skip {
		switch {
		case source && !ready():
			fmt.Fprintf(c.Stdout, "✗ --skip-build --source was passed but no desktop dist found at: %s\n  Pre-build first:  cd apps/desktop && pnpm run build\n  Or drop --skip-build to install dependencies and build automatically.\n", dist)
			return 1
		case source && !desktopFile(filepath.Join(electron, "package.json")):
			fmt.Fprintf(c.Stdout, "✗ --skip-build --source requires existing desktop workspace dependencies.\n  Install first:  cd %s && pnpm install --frozen-lockfile\n  Or drop --skip-build to install dependencies and build automatically.\n", root)
			return 1
		case source:
			fmt.Fprintln(c.Stdout, "→ Skipping desktop source build (--skip-build --source); using dist at "+dist)
		case packaged == "":
			fmt.Fprintf(c.Stdout, "✗ --skip-build was passed but no packaged desktop app was found at: %s\n  Pre-build first:  cd apps/desktop && pnpm run pack\n  Or drop --skip-build to package automatically.\n", filepath.Join(dir, "release"))
			return 1
		default:
			fmt.Fprintln(c.Stdout, "→ Skipping desktop package build (--skip-build); using "+packaged)
		}
	}
	if !ready() {
		fmt.Fprintln(c.Stderr, "Desktop build did not produce a launchable artifact at "+dir)
		return 1
	}
	if boolArg(c, "build_only") {
		if source {
			fmt.Fprintln(c.Stdout, "✓ Desktop source build ready at "+dist+" (not launching; --build-only)")
		} else {
			fmt.Fprintln(c.Stdout, "✓ Desktop packaged app ready: "+packaged+" (not launching; --build-only)")
		}
		return 0
	}
	env, flags := desktopOptions(c, exe)
	binary := packaged
	if source {
		path, err := os.ReadFile(filepath.Join(electron, "path.txt"))
		rel := strings.TrimSpace(strings.TrimPrefix(string(path), "\ufeff"))
		binary = filepath.Join(electron, "dist", rel)
		if err != nil || !filepath.IsLocal(rel) || !desktopFile(binary) {
			fmt.Fprintln(c.Stdout, "✗ Prepared Electron runtime is missing: "+binary)
			return 1
		}
		flags = []string{"."}
		fmt.Fprintln(c.Stdout, "→ Launching Hermes Desktop from source build...")
	} else {
		fmt.Fprintln(c.Stdout, "→ Launching packaged Hermes Desktop: "+binary)
	}
	if boolArg(c, "local") {
		flags = append(flags, "--local")
	}
	if boolArg(c, "close_preview") {
		flags = append(flags, "--close-preview")
	}
	if v := strArg(c, "_desktop_explicit_profile"); v != "" {
		flags = append(flags, "--profile", v)
	}
	cmd := exec.Command(binary, flags...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdout = c.Stdout
	cmd.Stderr = c.Stderr
	cmd.Stdin = c.Stdin
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode()
		}
		fmt.Fprintln(c.Stderr, err)
		return 1
	}
	return 0
}
