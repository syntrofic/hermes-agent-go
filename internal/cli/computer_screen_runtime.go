package cli

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

// This launcher never publishes an RFB TCP port. The X server uses an
// independent authentication cookie and an owner-only local Unix socket.
const desktopLauncher = `
set -eu
umask 077
export DISPLAY="$1" XAUTHORITY="$2/Xauthority" XDG_CONFIG_HOME="$2/xdg" XDG_CACHE_HOME="$2/cache" XDG_DATA_HOME="$2/share"
mkdir -p "$XDG_CONFIG_HOME" "$XDG_CACHE_HOME" "$XDG_DATA_HOME"
xauth -q -f "$XAUTHORITY" source -
Xvnc "$DISPLAY" -geometry "$3" -depth 24 -rfbport -1 -rfbunixpath "$2/rfb.sock" -rfbunixmode 0600 -SecurityTypes None -AlwaysShared -SendCutText=0 -desktop "hermes:$4" -auth "$XAUTHORITY" -nolisten tcp &
server=$!
trap 'kill "$server" 2>/dev/null || true' EXIT
i=0
until xdpyinfo -display "$DISPLAY" >/dev/null 2>&1; do
  kill -0 "$server" || exit 1
  i=$((i+1)); [ "$i" -lt 100 ] || exit 1
  sleep 0.1
done
setxkbmap -display "$DISPLAY" us || true
dbus-run-session -- /bin/sh -c '
  set -eu
  umask 077
  xfsettingsd --sm-client-disable --daemon || true
  xfwm4 --compositor=off --sm-client-disable &
  xfdesktop --sm-client-disable --disable-wm-check &
  printf "DISPLAY=%s\nXAUTHORITY=%s\nDBUS_SESSION_BUS_ADDRESS=%s\nXDG_CONFIG_HOME=%s\nXDG_CACHE_HOME=%s\nXDG_DATA_HOME=%s\n" "$DISPLAY" "$XAUTHORITY" "$DBUS_SESSION_BUS_ADDRESS" "$XDG_CONFIG_HOME" "$XDG_CACHE_HOME" "$XDG_DATA_HOME" >"$1/env.tmp"
  mv -f "$1/env.tmp" "$1/env"
  exec xfce4-panel --sm-client-disable --disable-wm-check
' hermes-desktop "$2"
`

func desktopBirth(pid int) float64 {
	ticks, err := proc.ProcessStartTime(pid)
	if err != nil {
		return 0
	}
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(b), "\n") {
		if raw, ok := strings.CutPrefix(line, "btime "); ok {
			seconds, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
			if err == nil {
				return float64(seconds) + float64(ticks)/100
			}
		}
	}
	return 0
}

func localScreenOwner(dir string) (int, string) {
	data, err := os.ReadFile(filepath.Join(dir, "launcher.pid"))
	if err != nil {
		return 0, ""
	}
	var pid int
	var birth float64
	if _, err := fmt.Sscan(string(data), &pid, &birth); err != nil || pid <= 1 || birth == 0 || desktopBirth(pid) != birth || proc.IsZombie(pid) {
		return 0, ""
	}
	display := ""
	env, _ := os.ReadFile(filepath.Join(dir, "env"))
	for _, line := range strings.Split(string(env), "\n") {
		if n, ok := strings.CutPrefix(line, "DISPLAY=:"); ok {
			if _, err := strconv.Atoi(n); err == nil {
				display = ":" + n
			}
		}
	}
	return pid, display
}

func startLocalScreen(dir, profile, geometry string) (string, error) {
	if !regexp.MustCompile(`^[1-9][0-9]{2,3}x[1-9][0-9]{2,3}$`).MatchString(geometry) {
		return "", errors.New("invalid screen geometry")
	}
	cfg, _ := config.LoadUser(home.ConfigPath())
	if where := setupValue(cfg, "terminal.backend", "local"); where != "local" && where != "host" {
		return "", errors.New("this profile uses a sandbox. Start its screen inside that sandbox")
	}
	if pid, _ := localScreenOwner(dir); pid != 0 {
		return "", errors.New("a screen launcher is already starting")
	}
	var number string
	for n := 90; n < 1000; n++ {
		if _, err := os.Lstat(fmt.Sprintf("/tmp/.X%d-lock", n)); !os.IsNotExist(err) {
			continue
		}
		if _, err := os.Lstat(fmt.Sprintf("/tmp/.X11-unix/X%d", n)); !os.IsNotExist(err) {
			continue
		}
		number = strconv.Itoa(n)
		break
	}
	if number == "" {
		return "", errors.New("no free X11 display")
	}
	for _, name := range []string{"rfb.sock", "launcher.pid", "env.tmp", "env", "Xauthority"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			return "", errors.New("existing desktop state has an unverified owner; refusing to replace it")
		}
	}
	log, err := os.OpenFile(filepath.Join(dir, "launcher.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return "", err
	}
	defer log.Close()
	display := ":" + number
	nonce := make([]byte, 16)
	_, _ = rand.Read(nonce)
	cmd := exec.Command("/bin/sh", "-c", desktopLauncher, "hermes-desktop", display, dir, geometry, profile)
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + os.Getenv("HOME"), "PATH=" + os.Getenv("PATH"), "LANG=" + os.Getenv("LANG"), "HERMES_DESKTOP_OWNER=" + dir}
	cmd.Stdin = strings.NewReader("add " + display + " . " + hex.EncodeToString(nonce) + "\n")
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	pid := cmd.Process.Pid
	go func() { _ = cmd.Wait() }()
	ready := false
	defer func() {
		if !ready {
			if proc.ProcessEnv(pid, "HERMES_DESKTOP_OWNER") == dir {
				_ = syscall.Kill(-pid, syscall.SIGTERM)
			}
			for _, name := range []string{"launcher.pid", "env", "Xauthority", "rfb.sock"} {
				_ = os.Remove(filepath.Join(dir, name))
			}
		}
	}()
	birth := desktopBirth(pid)
	if birth == 0 {
		return "", errors.New("could not verify launcher identity")
	}
	if err := os.WriteFile(filepath.Join(dir, "launcher.pid"), []byte(fmt.Sprintf("%d %.2f\n", pid, birth)), 0600); err != nil {
		return "", err
	}
	for until := time.Now().Add(15 * time.Second); time.Now().Before(until); time.Sleep(100 * time.Millisecond) {
		owner, screen := localScreenOwner(dir)
		if owner != pid {
			break
		}
		socket, err := os.Lstat(filepath.Join(dir, "rfb.sock"))
		if screen == display && err == nil && socket.Mode()&os.ModeSocket != 0 && socket.Mode().Perm()&0077 == 0 {
			ready = true
			return display, nil
		}
	}
	return "", errors.New("desktop did not become ready; see bot-desktop/launcher.log")
}

func stopLocalScreen(dir string) (bool, error) {
	pid, _ := localScreenOwner(dir)
	if pid == 0 {
		return false, nil
	}
	group, err := syscall.Getpgid(pid)
	args := proc.ProcessArgv(pid)
	if err != nil || group != pid || proc.ProcessEnv(pid, "HERMES_DESKTOP_OWNER") != dir || len(args) < 4 || args[2] != desktopLauncher || args[3] != "hermes-desktop" {
		return false, errors.New("refusing to stop an unverified screen launcher")
	}
	if owner, _ := localScreenOwner(dir); owner != pid {
		return false, nil
	}
	if err := syscall.Kill(-pid, syscall.SIGTERM); err != nil {
		return false, err
	}
	for until := time.Now().Add(10 * time.Second); time.Now().Before(until); time.Sleep(100 * time.Millisecond) {
		if owner, _ := localScreenOwner(dir); owner == 0 {
			for _, name := range []string{"launcher.pid", "env", "Xauthority", "rfb.sock"} {
				_ = os.Remove(filepath.Join(dir, name))
			}
			return true, nil
		}
	}
	return false, errors.New("desktop launcher did not stop")
}
