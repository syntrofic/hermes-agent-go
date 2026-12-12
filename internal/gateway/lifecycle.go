package gateway

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

var ErrNotInstalled = errors.New("gateway service is not installed")

func (s *Supervisor) scopeLabel() string {
	if s.System {
		return "System"
	}
	return "User"
}

func (s *Supervisor) Command(w io.Writer, verb string, opt InstallOptions) error {
	if verb != "install" && verb != "uninstall" && verb != "start" && verb != "stop" && verb != "restart" {
		return errors.New("unsupported gateway service action")
	}
	installed, err := s.existing(verb == "install" && opt.ForceUnitPath)
	if err != nil {
		return err
	}
	if verb == "install" {
		if installed && opt.IfMissing {
			return nil
		}
		if installed && !opt.Force && !opt.ForceUnitPath {
			fmt.Fprintf(w, "Service already installed at: %s\nUse --force to reinstall\n", s.Path())
			return nil
		}
		return s.install(w, opt, installed)
	}
	if !installed {
		if verb == "start" && s.Platform == "darwin" {
			text, err := s.definition("")
			if err != nil {
				return err
			}
			fmt.Fprintln(w, "↻ launchd plist missing; regenerating service definition")
			if err := s.writeDefinition(text, false); err != nil {
				return err
			}
			return s.launchdReload(w)
		}
		return ErrNotInstalled
	}
	if s.Platform == "darwin" {
		return s.launchdAction(w, verb)
	}
	return s.systemdAction(w, verb)
}

func (s *Supervisor) install(w io.Writer, opt InstallOptions, replace bool) error {
	text, err := s.definition(opt.RunAsUser)
	if err != nil {
		return err
	}
	if s.Platform == "darwin" {
		fmt.Fprintf(w, "Installing launchd service to: %s\n", s.Path())
	} else {
		fmt.Fprintf(w, "Installing %s systemd service to: %s\n", strings.ToLower(s.scopeLabel()), s.Path())
	}
	loaded := replace && s.Platform == "darwin" && s.Inspect().Loaded
	if err := s.writeDefinition(text, replace); err != nil {
		return err
	}
	if s.Platform == "darwin" {
		if loaded {
			if _, err := s.invoke(90*time.Second, "launchctl", "bootout", s.target()); err != nil {
				return err
			}
		}
		if opt.StartNow || loaded {
			if _, err := s.invoke(30*time.Second, "launchctl", "bootstrap", s.domain(), s.Path()); err != nil {
				return err
			}
			fmt.Fprint(w, "\n✓ Service installed and loaded!\n\nNext steps:\n  hermes gateway status             # Check status\n")
			fmt.Fprintf(w, "  tail -f %s/logs/gateway.log  # View logs\n", s.ProfileHome)
		} else {
			fmt.Fprint(w, "\n✓ Service installed, not started (launchd starts it at your next login)\n\nNext steps:\n  hermes gateway start              # Start it now\n  hermes gateway status             # Check status\n")
		}
		return nil
	}
	if _, err := s.invoke(30*time.Second, "systemctl", "daemon-reload"); err != nil {
		return err
	}
	enabled := ""
	if opt.StartOnLogin {
		if _, err := s.invoke(30*time.Second, "systemctl", "enable", s.Name()); err != nil {
			return err
		}
		enabled = " and enabled"
	} else if replace {
		if _, err := s.invoke(30*time.Second, "systemctl", "disable", s.Name()); err != nil {
			return err
		}
	}
	sudo, flag, userFlag := "", "", "--user "
	if s.System {
		sudo, flag, userFlag = "sudo ", " --system", ""
	}
	fmt.Fprintf(w, "\n✓ %s service installed%s!\n\nNext steps:\n", s.scopeLabel(), enabled)
	fmt.Fprintf(w, "  %shermes gateway start%s              # Start the service\n", sudo, flag)
	fmt.Fprintf(w, "  %shermes gateway status%s             # Check status\n", sudo, flag)
	fmt.Fprintf(w, "  journalctl %s-u %s -f  # View logs\n\n", userFlag, s.Name())
	if opt.StartNow {
		return s.systemdAction(w, "start")
	}
	return nil
}

func (s *Supervisor) systemdAction(w io.Writer, verb string) error {
	if verb == "uninstall" {
		for _, command := range []string{"stop", "disable"} {
			if _, err := s.invoke(90*time.Second, "systemctl", command, s.Name()); err != nil {
				return err
			}
		}
		if err := os.Remove(s.Path()); err != nil {
			return err
		}
		fmt.Fprintf(w, "✓ Removed %s\n", s.Path())
		if _, err := s.invoke(30*time.Second, "systemctl", "daemon-reload"); err != nil {
			return err
		}
	} else if _, err := s.invoke(90*time.Second, "systemctl", verb, s.Name()); err != nil {
		return err
	}
	fmt.Fprintf(w, "✓ %s service %s\n", s.scopeLabel(), servicePast[verb])
	return nil
}

var servicePast = map[string]string{"start": "started", "stop": "stopped", "restart": "restarted", "uninstall": "uninstalled"}

func launchdUnloaded(err error) bool {
	var failure *managerExit
	return errors.As(err, &failure) && (failure.code == 3 || failure.code == 113 || failure.code == 125)
}

func (s *Supervisor) launchdReload(w io.Writer) error {
	if _, err := s.invoke(30*time.Second, "launchctl", "bootstrap", s.domain(), s.Path()); err != nil {
		return err
	}
	if _, err := s.invoke(30*time.Second, "launchctl", "kickstart", s.target()); err != nil {
		return err
	}
	fmt.Fprintln(w, "✓ Service started")
	return nil
}

func (s *Supervisor) launchdAction(w io.Writer, verb string) error {
	switch verb {
	case "stop", "uninstall":
		if _, err := s.invoke(90*time.Second, "launchctl", "bootout", s.target()); err != nil {
			// launchctl uses these statuses when the job has already been unloaded.
			if !launchdUnloaded(err) {
				return err
			}
		}
		if verb == "uninstall" {
			if err := os.Remove(s.Path()); err != nil {
				return err
			}
			fmt.Fprintf(w, "✓ Removed %s\n", s.Path())
		}
	case "start":
		if _, err := s.invoke(30*time.Second, "launchctl", "kickstart", s.target()); err != nil {
			if !launchdUnloaded(err) {
				return err
			}
			fmt.Fprintln(w, "↻ launchd job was unloaded; reloading service definition")
			return s.launchdReload(w)
		}
	case "restart":
		if !s.Inspect().Loaded {
			if _, err := s.invoke(30*time.Second, "launchctl", "bootstrap", s.domain(), s.Path()); err != nil {
				return err
			}
		} else {
			if _, err := s.invoke(90*time.Second, "launchctl", "kickstart", "-k", s.target()); err != nil {
				return err
			}
		}
	}
	fmt.Fprintf(w, "✓ Service %s\n", servicePast[verb])
	return nil
}
