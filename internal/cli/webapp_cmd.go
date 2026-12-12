package cli

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/gatewayattach"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/webapp"
)

func init() { Register("webapp", cmdWebapp) }

const (
	webappRestart   = "hermes gateway restart"
	webappRetry     = "The gateway reads these settings when it starts: after fixing them, run " + webappRestart + "."
	webappOldConfig = "The gateway started before the Webapp was turned on. Restart it to serve the Webapp: " + webappRestart
)

func cmdWebapp(c *Ctx) int {
	target := home.Dir()
	if home.IsProfileShaped(target) && !home.NamedProfileIsLive(target) {
		fmt.Fprintln(c.Stderr, "Error:", unknownProfileError(filepath.Base(target)))
		return 1
	}
	if boolArg(c, "status") {
		return webappStatus(c, target)
	}
	if boolArg(c, "sign_out") {
		return webappSignOut(c, target)
	}
	buildOnly := boolArg(c, "build_only")
	if !buildOnly {
		settings := webapp.ReadSettings(target)
		if !settings.Enabled {
			status, err := gatewayattach.WebappQuery(target, "webapp-status")
			if err == nil && status.State == "serving" {
				fmt.Fprintf(c.Stdout, "%s no longer turns the Webapp on, but the running gateway still serves it at %s until it restarts. Run %s to apply the config.\n", filepath.Join(target, "config.yaml"), status.URL, webappRestart)
			} else {
				fmt.Fprintln(c.Stdout, webappOff(target, settings, "run hermes webapp again"))
			}
			return 1
		}
	}
	if err := prepareWebapp(c); err != nil {
		fmt.Fprintln(c.Stdout, "✗", err)
		if os.Getenv("HERMES_WEBAPP_DIST") == "" {
			fmt.Fprintln(c.Stdout, "  Build it explicitly:\n    hermes webapp --build-only")
		}
		return 1
	}
	if buildOnly {
		fmt.Fprintln(c.Stdout, "Webapp bundle ready.")
		return 0
	}
	result := gatewayattach.EnsureRuntime(target, 60*time.Second, false)
	if !gatewayattach.Attachable(result) {
		cause := string(result.State)
		detail := result.Detail
		if detail == "" {
			detail = result.ReasonCode
		}
		if detail != "" {
			cause += ": " + detail
		}
		fmt.Fprintf(c.Stdout, "The gateway did not start (%s).\n", cause)
		return 1
	}
	link, err := gatewayattach.WebappQuery(target, "webapp-launch")
	if err != nil {
		status, _ := gatewayattach.WebappQuery(target, "webapp-status")
		if status.State == "off" {
			fmt.Fprintln(c.Stdout, webappOldConfig)
		} else {
			fmt.Fprintln(c.Stdout, err)
			if status.State == "unavailable" && !strings.HasPrefix(status.Reason, webapp.NotBuilt) {
				fmt.Fprintln(c.Stdout, webappRetry)
			}
		}
		return 1
	}
	if !localWebappLink(link.URL) || link.Expires <= 0 {
		fmt.Fprintln(c.Stdout, "The gateway returned an invalid private Webapp link.")
		return 1
	}
	if !boolArg(c, "no_open") && openPrivateWebapp(target, link.URL) {
		fmt.Fprintln(c.Stdout, "Opened the Webapp in your browser.")
		rerun := "hermes webapp --no-open"
		if home.IsProfileShaped(target) {
			rerun = "hermes -p " + filepath.Base(target) + " webapp --no-open"
		}
		fmt.Fprintf(c.Stdout, "If no browser opened, run `%s` for a link.\n", rerun)
		return 0
	}
	fmt.Fprintf(c.Stdout, "Open this link in your browser within %d seconds. It works once and signs the browser in as you, so keep it private:\n  %s\n", link.Expires, link.URL)
	return 0
}

func webappOff(dir string, settings webapp.Settings, then string) string {
	if settings.Reason != "" {
		return "The Webapp is off: " + settings.Reason + ". Fix it, then " + then + "."
	}
	if settings.Enabled {
		return webappOldConfig
	}
	return "The Webapp is off. Set webapp.enabled: true in " + filepath.Join(dir, "config.yaml") + ", then " + then + "."
}

func webappStatus(c *Ctx, target string) int {
	status, err := gatewayattach.WebappQuery(target, "webapp-status")
	settings := webapp.ReadSettings(target)
	if err != nil {
		if errors.Is(err, gatewayattach.ErrNoWebappControl) && !settings.Enabled {
			fmt.Fprintln(c.Stdout, webappOff(target, settings, "run hermes webapp"))
		} else {
			fmt.Fprintln(c.Stdout, err)
		}
		return 1
	}
	switch status.State {
	case "serving":
		fmt.Fprintln(c.Stdout, "Serving at", status.URL)
		if !settings.Enabled {
			fmt.Fprintf(c.Stdout, "%s no longer turns the Webapp on: it stops at the next gateway restart (%s).\n", filepath.Join(target, "config.yaml"), webappRestart)
		}
	case "starting":
		fmt.Fprintln(c.Stdout, "The gateway is still starting the Webapp. Run hermes webapp --status again in a moment.")
	case "off":
		fmt.Fprintln(c.Stdout, webappOff(target, settings, "run "+webappRestart))
	default:
		fmt.Fprintln(c.Stdout, "Unavailable:", status.Reason)
		if !strings.HasPrefix(status.Reason, webapp.NotBuilt) {
			fmt.Fprintln(c.Stdout, webappRetry)
		}
	}
	return 0
}

func webappSignOut(c *Ctx, target string) int {
	for attempt := 0; attempt <= 60; attempt++ {
		result, err := gatewayattach.WebappQuery(target, "webapp-sign-out")
		if err == nil && result.SignedOut {
			switch {
			case !result.Serving:
				fmt.Fprintln(c.Stdout, "The gateway is not serving the Webapp, so no browser is connected to it. Replaced its stored browser credential: every browser must sign in again once it serves the Webapp.")
			case result.Closed == nil:
				fmt.Fprintf(c.Stdout, "Replaced the Webapp's browser credential. Restart the gateway (%s) to sign out browsers that signed in with a password or an account too.\n", webappRestart)
			default:
				plural := "s"
				if *result.Closed == 1 {
					plural = ""
				}
				fmt.Fprintf(c.Stdout, "Signed out of every Webapp tab: closed %d browser connection%s. Run hermes webapp to open it again.\n", *result.Closed, plural)
			}
			return 0
		}
		status, probeErr := gatewayattach.DiscoverEndpoint(target, time.Second)
		if probeErr == nil && status.State == gatewayattach.StateStarting {
			if attempt < 60 {
				time.Sleep(500 * time.Millisecond)
			}
			continue
		}
		if probeErr == nil && status.State == gatewayattach.StateAbsent && errors.Is(err, gatewayattach.ErrNoWebappControl) {
			if err = gatewayattach.RotateWebappOffline(target); err == nil {
				fmt.Fprintln(c.Stdout, "No gateway is running for this profile. Replaced the stored Webapp credential: every browser must sign in again when the gateway next serves the Webapp.")
				return 0
			}
		}
		if errors.Is(err, gatewayattach.ErrNoWebappControl) || err == nil {
			err = fmt.Errorf("the gateway did not answer (state: %s)", status.State)
		}
		fmt.Fprintln(c.Stdout, "Nobody was signed out:", err)
		return 1
	}
	fmt.Fprintln(c.Stdout, "The gateway is still starting, so nobody was signed out. Run hermes webapp --sign-out again once it is up (hermes gateway restart if it never comes up).")
	return 1
}

func localWebappLink(link string) bool {
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Path != "/webapp/launch" || u.RawQuery != "" || !net.ParseIP(u.Hostname()).IsLoopback() {
		return false
	}
	q, err := url.ParseQuery(u.Fragment)
	return err == nil && len(q["ticket"]) == 1 && len(q.Get("ticket")) == 43
}

func openPrivateWebapp(dir, link string) bool {
	if os.Getenv("WSL_DISTRO_NAME") != "" || os.Getenv("WSL_INTEROP") != "" {
		return false
	}
	page, err := webapp.LaunchPage(dir, link)
	if err != nil {
		return false
	}
	uri := (&url.URL{Scheme: "file", Path: page}).String()
	var opened bool
	if runtime.GOOS == "darwin" && os.Getenv("BROWSER") == "" {
		cmd := exec.Command("/usr/bin/open", uri)
		cmd.Env = proc.EnvList(proc.ScrubEnv(proc.EnvironMap(), nil))
		opened = cmd.Run() == nil
	} else {
		opened = openBrowser(uri)
	}
	if !opened {
		_ = os.Remove(page)
	}
	return opened
}

func webappLazyBuildAllowed() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("HERMES_DISABLE_LAZY_INSTALLS"))) {
	case "1", "true", "yes":
		return false
	}
	cfg, err := config.Load(home.ConfigPath())
	if err != nil {
		return false
	}
	allowed, ok := config.GetNested(cfg, []string{"security", "allow_lazy_installs"})
	return !ok || allowed == true
}

func prepareWebapp(c *Ctx) error {
	dist := webapp.Dist()
	force := boolArg(c, "force_build")
	if os.Getenv("HERMES_WEBAPP_DIST") != "" {
		if !webapp.HasIndex(dist) {
			return fmt.Errorf("HERMES_WEBAPP_DIST is set but no Webapp renderer exists at %s", dist)
		}
		if force {
			return fmt.Errorf("The Webapp renderer at %s comes from HERMES_WEBAPP_DIST and cannot be rebuilt here", dist)
		}
		fmt.Fprintln(c.Stdout, "→ Using Hermes Webapp renderer from HERMES_WEBAPP_DIST:", dist)
		return nil
	}
	if boolArg(c, "skip_build") {
		if !webapp.HasIndex(dist) {
			return fmt.Errorf("--skip-build was passed but no Webapp renderer exists at %s", dist)
		}
		fmt.Fprintf(c.Stdout, "→ Reusing Hermes Webapp renderer at %s (--skip-build)\n", dist)
		return nil
	}
	current := func() bool {
		if force || !webapp.Current(dist) {
			return false
		}
		fmt.Fprintln(c.Stdout, "✓ Hermes Webapp renderer is up to date:", dist)
		return true
	}
	if current() {
		return nil
	}
	if !force && !boolArg(c, "build_only") && !webappLazyBuildAllowed() {
		return errors.New("Browser-hosted Desktop build failed: automatic dependency installation is disabled")
	}
	base := filepath.Dir(dist)
	script := filepath.Join(filepath.Dir(base), "scripts", "build_webapp.sh")
	if filepath.Base(base) != "dist" || !desktopFile(script) {
		return fmt.Errorf("Browser-hosted Desktop build failed: build script unavailable at %s", script)
	}
	if err := os.MkdirAll(base, 0755); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(base, ".webapp-build.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	if current() {
		return nil
	}
	cmd := exec.Command("/bin/sh", script)
	cmd.Dir = filepath.Dir(base)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = c.Stdin, c.Stdout, c.Stderr
	cmd.Env = proc.EnvList(proc.ScrubEnv(proc.EnvironMap(), nil))
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("Browser-hosted Desktop build failed: %w", err)
	}
	if !webapp.Current(dist) {
		return errors.New("Browser-hosted Desktop build failed: missing or stale build receipt")
	}
	fmt.Fprintln(c.Stdout, "✓ Hermes Webapp renderer built:", dist)
	return nil
}
