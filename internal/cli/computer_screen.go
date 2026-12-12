package cli

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/gateway"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func init() {
	for _, path := range []string{"computer-use screen", "computer-use screen status", "computer-use screen start", "computer-use screen stop", "computer-use screen install"} {
		Register(path, cmdComputerScreen)
	}
}

var screenRequired = []string{"Xvnc", "xfwm4", "xfce4-panel", "xfdesktop", "xfsettingsd", "dbus-run-session", "xauth", "xdpyinfo", "setxkbmap", "xprop"}
var screenPackages = map[string]string{
	"apt-get": "install -y --no-install-recommends tigervnc-standalone-server xfce4-panel xfwm4 xfdesktop4 xfce4-settings xfce4-terminal dbus-x11 x11-xserver-utils x11-utils x11-xkb-utils xauth fonts-dejavu-core",
	"dnf":     "install -y tigervnc-x11-server xfce4-panel xfwm4 xfdesktop xfce4-settings xfce4-terminal dbus-daemon xsetroot xset xdpyinfo xprop xorg-x11-xauth setxkbmap dejavu-sans-fonts",
	"pacman":  "-S --needed --noconfirm tigervnc xfce4-panel xfwm4 xfdesktop xfce4-settings xfce4-terminal dbus xorg-xsetroot xorg-xset xorg-xdpyinfo xorg-xprop xorg-xauth xorg-setxkbmap ttf-dejavu",
}

var screenLookup = exec.LookPath
var screenStart = startLocalScreen
var screenStop = stopLocalScreen
var screenOwner = localScreenOwner
var screenRunInstall = func(c *Ctx, args []string) int {
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = c.Stdin, c.Stdout, c.Stderr
	cmd.Env = cuaEnv()
	if err := cmd.Run(); err != nil {
		if failure, ok := err.(*exec.ExitError); ok {
			return failure.ExitCode()
		}
		return 1
	}
	return 0
}

func screenDir() string { return filepath.Join(home.Dir(), "bot-desktop") }

type desktopInfo struct {
	profile, geometry, display, installer string
	pid                                   int
	missing                               []string
}

func desktopView() desktopInfo {
	cfg, _ := config.LoadUser(home.ConfigPath())
	profile := gateway.ActiveProfileName()
	st := desktopInfo{profile: profile, geometry: setupValue(cfg, "bot_desktop.geometry", "1440x900"), missing: []string{}}
	if cuaPlatform != "linux" {
		st.missing = screenRequired
		return st
	}
	for _, binary := range screenRequired {
		if _, err := screenLookup(binary); err != nil {
			st.missing = append(st.missing, binary)
		}
	}
	if len(st.missing) > 0 {
		for _, bin := range []string{"apt-get", "dnf", "pacman"} {
			if _, err := screenLookup(bin); err == nil {
				st.installer = bin + " " + screenPackages[bin]
				if os.Geteuid() != 0 {
					st.installer = "sudo " + st.installer
				}
				break
			}
		}
	}
	st.pid, st.display = screenOwner(screenDir())
	return st
}

func screenLease() map[string]any {
	l := map[string]any{"holder": "agent", "viewer_id": nil, "viewer_hash": nil, "since": float64(time.Now().UnixNano()) / 1e9, "reason": "", "epoch": 0}
	path := filepath.Join(screenDir(), "lease.json")
	fi, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return l
	}
	var row *pyval.Map
	if err == nil && fi.Mode().IsRegular() && fi.Size() <= 65536 {
		row, _ = readJSONFile(path).(*pyval.Map)
	}
	if row == nil || (row.M["holder"] != "agent" && row.M["holder"] != "human") {
		l["holder"] = "human"
		l["reason"] = "lease file unreadable"
		return l
	}
	l["holder"] = row.M["holder"]
	for _, k := range []string{"epoch", "since"} {
		switch row.M[k].(type) {
		case int64, float64:
			l[k] = row.M[k]
		}
	}
	if viewer := authString(row, "viewer_id"); viewer != "" {
		digest := sha256.Sum256([]byte(viewer))
		l["viewer_hash"] = fmt.Sprintf("%x", digest[:6])
		l["reason"] = strings.ReplaceAll(cuaText(row.M["reason"]), viewer, "<hidden>")
	} else {
		l["reason"] = cuaText(row.M["reason"])
	}
	return l
}

func (st desktopInfo) running() bool { return st.pid > 1 && st.display != "" }

func (st desktopInfo) status(c *Ctx) int {
	running, installed := st.running(), len(st.missing) == 0
	if boolArg(c, "json") {
		var pid, socket any
		if st.pid > 1 {
			pid = st.pid
		}
		if path := filepath.Join(screenDir(), "rfb.sock"); running {
			if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSocket != 0 {
				socket = path
			}
		}
		cuaJSON(c.Stdout, map[string]any{"blocker": nil, "browser": nil, "display": cuaNullable(st.display), "geometry": st.geometry, "image_switch": nil, "install_command": cuaNullable(st.installer), "installed": installed, "lease": screenLease(), "memory_available_mb": nil, "memory_limit_mb": nil, "missing": st.missing, "pid": pid, "placement": "gateway", "profile": st.profile, "running": running, "socket": socket, "supported": cuaPlatform == "linux"})
	} else if cuaPlatform != "linux" {
		fmt.Fprintln(c.Stdout, "Bot Desktop screens run on Linux gateway hosts only (this host keeps its real display).")
	} else if !installed {
		fmt.Fprintln(c.Stdout, "Bot Desktop: packages missing → "+strings.Join(st.missing, ", "))
		command := st.installer
		if command == "" {
			command = "hermes computer-use screen install"
		}
		fmt.Fprintln(c.Stdout, "  Install: "+command)
	} else if running {
		lease := screenLease()
		holder := "agent"
		if lease["holder"] == "human" {
			holder = fmt.Sprintf("human (viewer %v)", lease["viewer_hash"])
		}
		fmt.Fprintf(c.Stdout, "Bot Desktop [%s]: running on DISPLAY %s (%s), pid %d\n  control: %s   rfb socket: %s\n  View it: Hermes Desktop → Bots → this bot → Screen\n", st.profile, st.display, st.geometry, st.pid, holder, filepath.Join(screenDir(), "rfb.sock"))
	} else {
		fmt.Fprintf(c.Stdout, "Bot Desktop [%s]: installed, not running. Start: hermes computer-use screen start\n", st.profile)
	}
	if running {
		return 0
	}
	return 1
}

func (st desktopInfo) install(c *Ctx) int {
	if cuaPlatform != "linux" {
		fmt.Fprintln(c.Stdout, "Bot Desktop screens run on Linux gateway hosts only.")
		return 1
	}
	if len(st.missing) == 0 {
		fmt.Fprintln(c.Stdout, "Bot Desktop: packages already installed.")
		return 0
	}
	if st.installer == "" {
		fmt.Fprintln(c.Stdout, "Bot Desktop: no supported package manager (apt/dnf/pacman) found. Install TigerVNC (Xvnc) and the Xfce core (xfwm4, xfce4-panel, xfdesktop, xfce4-settings) by hand.")
		return 1
	}
	fmt.Fprintln(c.Stdout, "Bot Desktop: installing → "+st.installer)
	if !boolArg(c, "yes") && interactive(c) {
		if yes, ok := setupConfirm(c, "Proceed?", true); !ok || !yes {
			return 1
		}
	}
	if strings.HasPrefix(st.installer, "sudo ") {
		if _, err := screenLookup("sudo"); err != nil {
			fmt.Fprintln(c.Stdout, "Bot Desktop: this host has no sudo. Run as root on the host:\n  "+strings.TrimPrefix(st.installer, "sudo "))
			return 1
		}
	}
	if rc := screenRunInstall(c, strings.Fields(st.installer)); rc != 0 {
		fmt.Fprintf(c.Stdout, "Bot Desktop: installer exited %d\n", rc)
		return rc
	}
	if missing := desktopView().missing; len(missing) > 0 {
		fmt.Fprintln(c.Stdout, "Bot Desktop: still missing "+strings.Join(missing, ", "))
		return 1
	}
	fmt.Fprintln(c.Stdout, "Bot Desktop: ready. Start with `hermes computer-use screen start` or from Hermes Desktop.")
	return 0
}

func screenLock(name string) (func(), error) {
	dir := screenDir()
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	fi, err := os.Lstat(dir)
	if err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("invalid desktop directory")
	}
	if err := os.Chmod(dir, 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		file.Close()
		return nil, err
	}
	return func() { _ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN); _ = file.Close() }, nil
}

func cmdComputerScreen(c *Ctx) int {
	action := strArg(c, "computer_use_screen_action")
	if action == "" {
		return platformHelp(c, 0, "computer-use", "screen")
	}
	st := desktopView()
	switch action {
	case "status":
		return st.status(c)
	case "install":
		return st.install(c)
	case "stop":
		if cuaPlatform != "linux" {
			fmt.Fprintln(c.Stdout, "Bot Desktop: was not running")
			return 0
		}
		unlock, err := screenLock("lease.lock")
		if err != nil {
			return authFailure(c, err)
		}
		defer unlock()
		if screenLease()["holder"] == "human" && !boolArg(c, "force") {
			fmt.Fprintln(c.Stdout, "Bot Desktop: a human holds this screen; re-run with --force to take it down anyway.")
			return 1
		}
		release, err := screenLock("start.lock")
		if err != nil {
			return authFailure(c, err)
		}
		defer release()
		stopped, err := screenStop(screenDir())
		if err != nil {
			return authFailure(c, err)
		}
		if stopped {
			fmt.Fprintln(c.Stdout, "Bot Desktop: stopped")
		} else {
			fmt.Fprintln(c.Stdout, "Bot Desktop: was not running")
		}
		return 0
	case "start":
		if cuaPlatform != "linux" {
			fmt.Fprintln(c.Stdout, "Bot Desktop: Bot Desktop runs on Linux gateway hosts only")
			return 1
		}
		if len(st.missing) > 0 {
			fmt.Fprintf(c.Stdout, "Bot Desktop: Bot Desktop needs %s on the gateway host. Install: %s\n", strings.Join(st.missing, ", "), st.installer)
			return 1
		}
		unlock, err := screenLock("start.lock")
		if err != nil {
			return authFailure(c, err)
		}
		defer unlock()
		st = desktopView()
		if !st.running() {
			st.display, err = screenStart(screenDir(), st.profile, st.geometry)
			if err != nil {
				fmt.Fprintln(c.Stdout, "Bot Desktop: "+err.Error())
				return 1
			}
		}
		fmt.Fprintf(c.Stdout, "Bot Desktop [%s]: running on DISPLAY %s (%s)\n", st.profile, st.display, st.geometry)
		return 0
	}
	return 2
}
