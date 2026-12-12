package gatewayattach

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"
)

// The executable installs this once, before parsing CLI arguments. Embedders
// and unit tests run an in-process owner they can stop directly.
var startProcess func(string, bool) error

func UseProcessLauncher() {
	startProcess = func(dir string, idle bool) error {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		args := []string{"gateway", "run"}
		if idle {
			args = append(args, "--idle-exit")
		}
		cmd := exec.Command(exe, args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		for _, entry := range os.Environ() {
			name, _, _ := strings.Cut(entry, "=")
			if name == "HERMES_HOME" || slices.Contains(ClientLaunchEnv, name) || strings.HasPrefix(name, "HERMES_TUI_") {
				continue
			}
			cmd.Env = append(cmd.Env, entry)
		}
		cmd.Env = append(cmd.Env, "HERMES_HOME="+dir)
		if err := cmd.Start(); err != nil {
			return err
		}
		go func() { _ = cmd.Wait() }()
		return nil
	}
}

func (s *TicketStore) connected() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clients++
}
func (s *TicketStore) disconnected() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clients--
	s.lastUse = time.Now()
}

func (o *Owner) Wait(ctx context.Context, idle time.Duration) {
	var ticks <-chan time.Time
	if idle > 0 && o.cfg.Tickets != nil {
		t := time.NewTicker(min(idle, time.Second))
		defer t.Stop()
		ticks = t.C
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-o.done:
			return
		case <-ticks:
			s := o.cfg.Tickets
			s.mu.Lock()
			stop := s.clients == 0 && time.Since(s.lastUse) >= idle
			if stop {
				for _, e := range s.entries {
					if e.expires.After(time.Now()) {
						stop = false
						break
					}
				}
			}
			s.mu.Unlock()
			if stop {
				return
			}
		}
	}
}
