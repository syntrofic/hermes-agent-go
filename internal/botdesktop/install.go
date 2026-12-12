package botdesktop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

// No package name, executable, flag or password comes from RPC parameters.
// The user can authorize installation outside Hermes using the command
// shown in the status pane. Only an already privileged account may run it.
var packageCommands = []string{
	"apt-get install -y --no-install-recommends tigervnc-standalone-server xfce4-panel xfwm4 xfdesktop4 xfce4-settings xfce4-terminal dbus-x11 x11-xserver-utils x11-utils x11-xkb-utils xauth fonts-dejavu-core",
	"dnf install -y tigervnc-x11-server xfce4-panel xfwm4 xfdesktop xfce4-settings xfce4-terminal dbus-daemon xsetroot xset xdpyinfo xprop xorg-x11-xauth setxkbmap dejavu-sans-fonts",
	"pacman -S --needed --noconfirm tigervnc xfce4-panel xfwm4 xfdesktop xfce4-settings xfce4-terminal dbus xorg-xsetroot xorg-xset xorg-xdpyinfo xorg-xprop xorg-xauth xorg-setxkbmap ttf-dejavu",
}

func systemExecutable(name string) string {
	for _, dir := range []string{"/usr/bin", "/bin", "/usr/sbin", "/sbin"} {
		file := filepath.Join(dir, name)
		info, err := os.Stat(file)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 || info.Mode().Perm()&0111 == 0 {
			continue
		}
		if stat, ok := info.Sys().(*syscall.Stat_t); ok && stat.Uid == 0 {
			return file
		}
	}
	return ""
}

func packageCommand() []string {
	if runtime.GOOS != "linux" {
		return nil
	}
	for _, line := range packageCommands {
		args := strings.Fields(line)
		if systemExecutable(args[0]) == "" {
			continue
		}
		if os.Geteuid() != 0 {
			args = append([]string{"sudo"}, args...)
		}
		return args
	}
	return nil
}

var installer sync.Mutex

type installerOutput struct {
	pending bytes.Buffer
	line    func(string)
}

func (o *installerOutput) Write(data []byte) (int, error) {
	for _, ch := range data {
		if ch == '\n' || ch == '\r' || o.pending.Len() >= 4096 {
			if o.pending.Len() > 0 {
				o.line(o.pending.String())
				o.pending.Reset()
			}
		} else if ch >= 32 || ch == '\t' {
			o.pending.WriteByte(ch)
		}
	}
	return len(data), nil
}

// PrepareInstall is only called for a local operator after display.install.
// Never ask for credentials, forward a prompt, or launch graphical sudo.
func (d Desktop) PrepareInstall(ctx context.Context) (string, func(func(string)) int, error) {
	if runtime.GOOS != "linux" {
		return "", nil, errors.New(Unsupported)
	}
	if o := d.settings(); o.err != nil {
		return "", nil, o.err
	}
	args := packageCommand()
	if len(args) == 0 {
		return "", nil, errors.New("no supported package manager (apt-get, dnf, pacman) on this host")
	}
	command := strings.Join(args, " ")
	env := []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C", "DEBIAN_FRONTEND=noninteractive"}
	if args[0] == "sudo" {
		sudo, truth := systemExecutable("sudo"), systemExecutable("true")
		refused := fmt.Errorf("install needs administrator approval. Run on the host: %s", command)
		if sudo == "" || truth == "" {
			return "", nil, refused
		}
		probe := proc.Run(ctx, proc.Cmd{Argv: []string{sudo, "-n", truth}, Dir: "/", Env: env, Timeout: 3 * time.Second, MaxOutput: 1024})
		if probe.Err != nil || probe.ExitCode != 0 {
			return "", nil, refused
		}
		args[1] = systemExecutable(args[1])
		args = append([]string{sudo, "-n", "--"}, args[1:]...)
	} else {
		args[0] = systemExecutable(args[0])
	}
	if !installer.TryLock() {
		return "", nil, errors.New("a Bot Desktop install is already running")
	}
	return command, func(line func(string)) int {
		defer installer.Unlock()
		ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
		defer cancel()
		stream := &installerOutput{line: line}
		process, err := proc.StartWithOutput(ctx, proc.Cmd{Dir: "/", Argv: args, Env: env, Setsid: true}, stream, stream)
		if err != nil {
			line("install failed: " + err.Error())
			return 1
		}
		code, _ := process.Wait()
		_, _ = stream.Write([]byte("\n"))
		return code
	}, nil
}
