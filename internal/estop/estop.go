// Package estop implements the profile and fleet-wide emergency stop.
package estop

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

func Path(dir string) string { return filepath.Join(dir, "ESTOP") }
func paths(dir string) []string {
	primary := Path(dir)
	root := Path(home.RootForEnvHome(dir, dir))
	if primary == root {
		return []string{primary}
	}
	return []string{primary, root}
}

func Engaged(dir string) bool {
	for _, name := range paths(dir) {
		if _, err := os.Lstat(name); !os.IsNotExist(err) {
			return true
		}
	}
	return false
}
func Reason(dir string) string {
	for _, name := range paths(dir) {
		f, err := os.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			continue
		}
		info, statErr := f.Stat()
		if statErr != nil || !info.Mode().IsRegular() {
			f.Close()
			continue
		}
		b, e := io.ReadAll(io.LimitReader(f, 1<<20))
		f.Close()
		var data struct {
			Reason string `json:"reason"`
		}
		if e == nil && json.Unmarshal(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")), &data) == nil {
			return data.Reason
		}
	}
	return ""
}
func Engage(dir, reason string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	var why any
	if reason != "" {
		why = reason
	}
	state := map[string]any{"engaged_at": time.Now().UTC().Format("2006-01-02T15:04:05.000000+00:00"), "reason": why}
	f, err := os.CreateTemp(dir, ".estop-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	err = enc.Encode(state)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), Path(dir))
}
func Disengage(dir string) bool {
	lifted := false
	for _, name := range paths(dir) {
		if st, e := os.Lstat(name); e == nil && !st.IsDir() && os.Remove(name) == nil {
			lifted = true
		}
	}
	return lifted
}
func Reply(dir string) string {
	if !Engaged(dir) {
		return ""
	}
	tag := ""
	if reason := Reason(dir); reason != "" {
		tag = " (" + reason + ")"
	}
	return "⏸️ Hermes is paused" + tag + ". New work is on hold; run `hermes resume` to pick things back up."
}
func Command(args string) string { return CommandAt(home.Dir(), args) }

func CommandAt(dir, args string) string {
	args = strings.TrimSpace(args)
	switch strings.ToLower(args) {
	case "off", "resume", "stop", "disengage":
		if Disengage(dir) {
			return "▶️ Resumed — new work is accepted again."
		}
		return "Hermes wasn't paused."
	}
	already := Engaged(dir) && args == ""
	if already {
		args = Reason(dir)
	} else if err := Engage(dir, args); err != nil {
		return fmt.Sprintf("Could not pause Hermes: %v", err)
	}
	suffix := ""
	if args != "" {
		suffix = " (reason: " + args + ")"
	}
	if already {
		return "⏸️ Hermes is already paused" + suffix + ". Use `/pause off` to resume."
	}
	return "⏸️ Paused" + suffix + ". New cron/kanban/gateway work is on hold; in-flight work finishes normally. Use `/pause off` to resume."
}
