package botdesktop

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

// Pinned v0.23.6 launcher and wallpaper, extracted by scripts/oracle_display.py.
//
//go:embed launcher.sh
var launcher []byte

//go:embed wallpaper.png
var wallpaper []byte

var geometryPattern = regexp.MustCompile(`^[1-9][0-9]{1,4}x[1-9][0-9]{1,4}$`)
var displayPattern = regexp.MustCompile(`^:[2-8][0-9]$`)

// PublishedEnv is the verified Bot Desktop environment. Callers use its
// DISPLAY, Xauthority and XDG values for browser processes on this host.
func (d Desktop) PublishedEnv() map[string]string {
	pid, _ := d.process()
	if pid == 0 {
		return map[string]string{}
	}
	raw, err := d.read("env")
	if err != nil || raw == "" {
		return map[string]string{}
	}
	out := map[string]string{}
	for _, line := range strings.Split(raw, "\n") {
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		switch key {
		case "DISPLAY", "XAUTHORITY", "DBUS_SESSION_BUS_ADDRESS", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME":
			if value != "" {
				out[key] = value
			}
		}
	}
	if _, display := out["DISPLAY"]; !display {
		return map[string]string{}
	}
	return out
}

// Never signal an unverified numeric PID, a recycled PID, or a launcher belonging
// to a different user/profile. Store the Linux process's start ticks and boot ID.
func (d Desktop) identity(pid int) string {
	if runtime.GOOS != "linux" || pid < 2 {
		return ""
	}
	path := fmt.Sprintf("/proc/%d", pid)
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != os.Geteuid() {
		return ""
	}
	cmd, err := os.ReadFile(filepath.Join(path, "cmdline"))
	if err != nil || !bytes.Equal(cmd, []byte("/bin/bash\x00"+d.file("launcher.sh")+"\x00")) {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(path, "stat"))
	if err != nil {
		return ""
	}
	end := bytes.LastIndexByte(raw, ')')
	if end < 0 {
		return ""
	}
	fields := strings.Fields(string(raw[end+1:]))
	if len(fields) < 20 || fields[0] == "Z" || fields[2] != strconv.Itoa(pid) || fields[3] != strconv.Itoa(pid) {
		return ""
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%d %s %s", pid, fields[19], strings.TrimSpace(string(boot)))
}

func (d Desktop) launcherPID() int {
	raw, err := d.read("launcher.pid")
	if err != nil || raw == "" {
		return 0
	}
	field, _, _ := strings.Cut(raw, " ")
	pid, err := strconv.Atoi(field)
	if err != nil || raw != d.identity(pid) {
		return 0
	}
	return pid
}

func (d Desktop) process() (int, string) {
	pid := d.launcherPID()
	if pid == 0 {
		return 0, ""
	}
	raw, err := d.read("env")
	if err != nil {
		return 0, ""
	}
	num, err := d.read("display")
	if err != nil || !displayPattern.MatchString(":"+num) {
		return 0, ""
	}
	if !strings.HasPrefix(raw, "DISPLAY=:"+num+"\nXAUTHORITY="+d.file("Xauthority")+"\n") {
		return 0, ""
	}
	return pid, ":" + num
}

func (d Desktop) Socket() string {
	if pid, _ := d.process(); pid == 0 {
		return ""
	}
	path := d.file("rfb.sock")
	st, err := os.Lstat(path)
	if err != nil || !private(st, os.ModeSocket) {
		return ""
	}
	return path
}

func freeDisplay() int {
	table, err := os.ReadFile("/proc/net/unix")
	if err != nil {
		return 0
	}
	for n := 20; n <= 89; n++ {
		socket := fmt.Sprintf("/tmp/.X11-unix/X%d", n)
		_, sockErr := os.Lstat(socket)
		_, lockErr := os.Lstat(fmt.Sprintf("/tmp/.X%d-lock", n))
		if os.IsNotExist(sockErr) && os.IsNotExist(lockErr) && !bytes.Contains(table, []byte(socket+"\n")) {
			return n
		}
	}
	return 0
}

func (d Desktop) Start(ctx context.Context) error {
	o := d.settings()
	if o.err != nil {
		return o.err
	}
	if runtime.GOOS != "linux" {
		return errors.New(Unsupported)
	}
	if !geometryPattern.MatchString(o.geometry) || strings.ContainsAny(d.dir(), "|\n\r&\\<>\"") {
		return errors.New("invalid Bot Desktop path or geometry")
	}
	if absent := missing(true); len(absent) > 0 {
		reason := "Bot Desktop needs " + strings.Join(absent, ", ") + " on the gateway host"
		if command := packageCommand(); len(command) > 0 {
			return fmt.Errorf("%s. Install: %s", reason, strings.Join(command, " "))
		}
		return errors.New(reason + ", and no supported package manager (apt/dnf/pacman) is available to install them. Install TigerVNC (Xvnc) and the Xfce core components with this distro's own tooling.")
	}
	if err := d.ensure(); err != nil {
		return err
	}
	guard, err := lockFile(d.file("start.lock"))
	if err != nil {
		return err
	}
	defer guard.Close()
	if d.Socket() != "" {
		return d.Touch()
	}
	if d.launcherPID() != 0 {
		return errors.New("Bot Desktop is starting")
	}
	free, limit := memory()
	if reason := memoryBlocker(free, limit, o.need); reason != "" {
		return errors.New(reason)
	}
	if len(d.file("rfb.sock")) > 106 {
		return errors.New("Bot Desktop socket path too long")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	cache := os.Getenv("XDG_RUNTIME_DIR")
	if cache == "" {
		cache = filepath.Join(home, ".cache")
	}
	if err := os.MkdirAll(cache, 0700); err != nil {
		return err
	}
	alloc, err := lockFile(filepath.Join(cache, "hermes-bot-desktop-alloc.lock"))
	if err != nil {
		return err
	}
	defer alloc.Close()
	n := freeDisplay()
	if n == 0 {
		return errors.New("no free Bot Desktop display")
	}
	for _, name := range []string{"rfb.sock", "env", "env.tmp", "Xauthority", "launcher.pid"} {
		if err := os.Remove(d.file(name)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	for _, name := range []string{"xdg", "xdg/.cache", "xdg/.local-share"} {
		if err := os.Mkdir(d.file(name), 0700); err != nil && !os.IsExist(err) {
			return err
		}
		st, err := os.Lstat(d.file(name))
		if err != nil || !private(st, os.ModeDir) {
			return os.ErrPermission
		}
	}
	for name, data := range map[string][]byte{"launcher.sh": launcher, "wallpaper.png": wallpaper, "display": []byte(strconv.Itoa(n))} {
		if err := d.write(name, data); err != nil {
			return err
		}
	}
	env := map[string]string{
		"PATH": "/usr/local/bin:/usr/bin:/bin", "LANG": "C.UTF-8", "HOME": home,
		"HERMES_BD_PROFILE": o.name, "HERMES_BD_DISPLAY_NUM": strconv.Itoa(n),
		"HERMES_BD_SOCKET": d.file("rfb.sock"), "HERMES_BD_XAUTH": d.file("Xauthority"),
		"HERMES_BD_ENV_FILE": d.file("env"), "HERMES_BD_CONFIG_HOME": d.file("xdg"),
		"HERMES_BD_GEOMETRY": o.geometry, "HERMES_BD_WALLPAPER": d.file("wallpaper.png"),
	}
	if executable, execLine := DockBrowser(d.Home); executable != "" {
		env["HERMES_BD_BROWSER_EXEC"] = executable
		env["HERMES_BD_BROWSER_EXEC_LINE"] = execLine
	}
	if err := d.write("launcher.log", nil); err != nil {
		return err
	}
	log, err := os.OpenFile(d.file("launcher.log"), os.O_WRONLY|os.O_APPEND|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	process, err := proc.StartWithOutput(context.Background(), proc.Cmd{Argv: []string{"/bin/bash", d.file("launcher.sh")}, Dir: d.dir(), Env: proc.EnvList(env), Setsid: true}, log, log)
	if err != nil {
		return err
	}
	done := make(chan struct{})
	go func() { _, _ = process.Wait(); close(done) }()
	started := false
	defer func() {
		if !started {
			select {
			case <-done:
			default:
				process.KillTree()
			}
		}
	}()
	if id := d.identity(process.Pid); id != "" {
		if err := d.write("launcher.pid", []byte(id)); err != nil {
			return err
		}
	} else {
		return errors.New("could not verify Bot Desktop launcher identity")
	}
	timeout, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-timeout.Done():
			return errors.New("Bot Desktop did not become ready within 15 seconds")
		case <-done:
			return errors.New("Bot Desktop launcher exited during startup; see launcher.log")
		case <-tick.C:
			if d.Socket() != "" {
				_ = d.Touch()
				started = true
				go d.watchIdle(done, process.Pid)
				return nil
			}
		}
	}
}

func (d Desktop) watchIdle(done <-chan struct{}, pid int) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-done:
			return
		case <-tick.C:
			o := d.settings()
			if o.idle <= 0 || d.launcherPID() != pid {
				continue
			}
			st, err := os.Stat(d.file("activity"))
			if err != nil || time.Since(st.ModTime()).Minutes() < o.idle {
				continue
			}
			if d.Lease().Holder == Human {
				continue
			}
			if stopped, _ := d.Stop(false); stopped {
				return
			}
		}
	}
}

var HumanControl = errors.New("a human holds this screen; pass force: true to stop it anyway")

func (d Desktop) Stop(force bool) (bool, error) {
	if runtime.GOOS != "linux" && d.Lease().Holder == Agent {
		return false, nil
	}
	if err := d.ensure(); err != nil {
		return false, err
	}
	guard, err := lockFile(d.file("start.lock"))
	if err != nil {
		return false, err
	}
	defer guard.Close()
	l, _, err := d.Transition("", "", false, force)
	if err != nil {
		return false, err
	}
	if l.Holder == Human {
		return false, HumanControl
	}
	pid := d.launcherPID()
	if pid == 0 {
		return false, nil
	}
	if err := syscall.Kill(-pid, syscall.SIGTERM); err != nil {
		return false, err
	}
	for n := 0; n < 40 && d.launcherPID() == pid; n++ {
		time.Sleep(50 * time.Millisecond)
	}
	if d.launcherPID() == pid {
		if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil {
			return false, err
		}
	}
	for _, name := range []string{"launcher.pid", "rfb.sock", "env", "Xauthority"} {
		_ = os.Remove(d.file(name))
	}
	return true, nil
}

// Thumbnail captures only a verified private virtual display. A lease
// change during image capture suppresses the frame even after handback.
func (d Desktop) Thumbnail(ctx context.Context) map[string]any {
	before := d.Lease()
	suppress := func() map[string]any { return map[string]any{"data_url": nil, "suppressed": "human_has_control"} }
	if before.Holder == Human {
		return suppress()
	}
	result := map[string]any{"data_url": nil}
	pid, display := d.process()
	if pid == 0 || display == "" {
		return result
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return result
	}
	env := []string{"PATH=/usr/bin:/bin", "DISPLAY=" + display, "XAUTHORITY=" + d.file("Xauthority")}
	capture := proc.Run(ctx, proc.Cmd{Env: env, Timeout: 4 * time.Second, MaxOutput: 2 << 20, Argv: []string{ffmpeg, "-nostdin", "-v", "error", "-f", "x11grab", "-i", display, "-frames:v", "1", "-vf", "scale=960:600:force_original_aspect_ratio=decrease", "-f", "image2pipe", "-vcodec", "mjpeg", "pipe:1"}})
	after := d.Lease()
	if before.Epoch != after.Epoch || after.Holder == Human {
		return suppress()
	}
	if capture.ExitCode == 0 && !capture.Truncated && bytes.HasPrefix(capture.Stdout, []byte{255, 216}) && pid == d.launcherPID() {
		result["data_url"] = "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(capture.Stdout)
	}
	return result
}

// PublishedDisplay identifies the verified screen for change notifications.
func (d Desktop) PublishedDisplay() string {
	pid, display := d.process()
	if pid == 0 {
		return ""
	}
	return strconv.Itoa(pid) + display
}
