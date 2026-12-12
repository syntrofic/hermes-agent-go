package cli

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/profile"
	"github.com/syntrofic/hermes-agent-go/internal/server"
)

func profileActions() server.ProfileActions {
	return server.ProfileActions{
		Rename: func(name, target string) (string, error) {
			if name != "default" {
				if newName, e := home.CanonValid(target); e == nil {
					if path := filepath.Join(wrapperDir(), newName); lexists(path) && !profile.HasAlias(newName) {
						return "", errors.New("Alias path is already in use")
					}
				}
			}
			return renameProfileMode(io.Discard, io.Discard, name, target, true)
		},
		Delete: func(name string) (bool, error) {
			c := &Ctx{Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: io.Discard}
			e := deleteProfileMode(c, name, true, true)
			if e != nil && strings.Contains(e.Error(), "identity settlement is still pending") {
				return true, nil
			}
			return false, e
		},
		Export: func(name, output string, extra map[string]string) (string, error) {
			if output == "" {
				var e error
				output, e = profileExportPath(name)
				if e != nil {
					return "", e
				}
			}
			return exportProfileWithExtras(name, output, extra, true)
		},
		Import: func(archive, name string) (string, error) {
			if st, e := os.Lstat(archive); e == nil && (!st.Mode().IsRegular() || st.Size() > 512<<20) {
				return "", errors.New("Invalid profile archive")
			}
			path, e := importProfile(archive, name)
			if e == nil {
				profile.EnsureAlias(filepath.Base(path))
			}
			return path, e
		},
		Terminal: profileSetupTerminal,
	}
}

func profileSetupTerminal(name string) error {
	if !home.ProfileIDRe.MatchString(name) {
		return errors.New("Invalid profile name")
	}
	bin, e := os.Executable()
	if e != nil {
		return e
	}
	screen := []string{bin, "-p", name, "setup"}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		quoted := shQuote(bin) + " -p " + name + " setup"
		// Pass untrusted paths through argv, never interpolate into AppleScript.
		cmd = exec.Command("/usr/bin/osascript", "-e", `on run argv
   tell application "Terminal"
    activate
    do script (item 1 of argv)
   end tell
  end run`, "--", quoted)
	case "windows":
		cmd = exec.Command("cmd.exe", "/c", "start", "", bin, "-p", name, "setup")
	default:
		for _, terminal := range []struct{ path, sep string }{{"x-terminal-emulator", "-e"}, {"gnome-terminal", "--"}, {"konsole", "-e"}, {"xfce4-terminal", "-x"}, {"mate-terminal", "-x"}, {"lxterminal", "-e"}, {"tilix", "-e"}, {"alacritty", "-e"}, {"kitty", ""}, {"xterm", "-e"}} {
			path, err := exec.LookPath(terminal.path)
			if err != nil {
				continue
			}
			args := screen
			if terminal.sep != "" {
				args = append([]string{terminal.sep}, screen...)
			}
			cmd = exec.Command(path, args...)
			break
		}
	}
	if cmd == nil {
		return errors.New("No supported terminal emulator found")
	}
	if e = cmd.Start(); e != nil {
		return e
	}
	go cmd.Wait()
	return nil
}
