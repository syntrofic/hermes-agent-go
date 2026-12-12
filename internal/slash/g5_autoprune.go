package slash

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// /autoprune — official hermes_cli/prune_advisor.run_command (via slash_exec, printed
// by _say_block: a blank line before and after the reply).

const (
	gib                 = 1 << 30
	lowFreeFloor        = 2 * gib
	lowFreePercent      = 10.0
	lowFreeHeadroom     = 20 * gib
	autopruneSnoozeSecs = 7 * 86400
	autopruneSnoozeFile = ".auto_prune_prompt.json"
	autopruneSaveFailed = "Could not save sessions.auto_prune; check disk space and config.yaml permissions."
)

type diskSnapshot struct{ db, free, total int64 }

func (d diskSnapshot) low() bool {
	if d.total <= 0 {
		return false
	}
	pct := float64(d.free) * 100.0 / float64(d.total)
	return d.free < lowFreeFloor || (pct < lowFreePercent && d.free < lowFreeHeadroom)
}

// autopruneDisk is prune_advisor.disk_snapshot (state.db size + shutil.disk_usage of its dir).
func autopruneDisk(hermesHome string) (diskSnapshot, bool) {
	db := filepath.Join(hermesHome, "state.db")
	st, err := os.Stat(db)
	if err != nil {
		return diskSnapshot{}, false
	}
	var fs syscall.Statfs_t
	if err := syscall.Statfs(filepath.Dir(db), &fs); err != nil {
		return diskSnapshot{}, false
	}
	return diskSnapshot{st.Size(), int64(fs.Bavail) * statBlockSize(&fs), int64(fs.Blocks) * statBlockSize(&fs)}, true
}

// pruneGB is prune_advisor._gb.
func pruneGB(n int64) string {
	if n >= gib {
		return fmt.Sprintf("%.1f GB", float64(n)/gib)
	}
	if n < 0 {
		n = 0
	}
	return fmt.Sprintf("%.0f MB", float64(n)/(1024*1024))
}

// retentionDays is prune_advisor._retention_days (int(...) coercion, default 90).
func retentionDays(sessions *pyval.Map) int {
	v, ok := sessions.Get("retention_days")
	if !ok {
		return 90
	}
	days, ok := pyInt(v)
	if !ok || days < 0 {
		return 90
	}
	return days
}

// pyInt is Python int(v) for YAML scalars; ok=false where int() raises.
func pyInt(v any) (int, bool) {
	switch x := v.(type) {
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case int:
		return x, true
	case int64:
		return int(x), true
	case float64:
		if x != x || x > 1e18 || x < -1e18 {
			return 0, false
		}
		return int(x), true
	case string:
		s := strings.ReplaceAll(strings.TrimSpace(x), "_", "")
		n, err := strconv.Atoi(s)
		if err != nil || s == "" {
			return 0, false
		}
		return n, true
	}
	return 0, false
}

// PyTruthy is Python bool(v) for YAML scalars and containers.
func PyTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case int:
		return x != 0
	case int64:
		return x != 0
	case float64:
		return x != 0
	case string:
		return x != ""
	case *pyval.Map:
		return x != nil && len(x.Keys) > 0
	case []any:
		return len(x) > 0
	}
	return true
}

func autopruneOn(sessions *pyval.Map) bool {
	v, _ := sessions.Get("auto_prune")
	return PyTruthy(v)
}

func cmdAutoprune(args, _ string, env *Env) Result {
	return Result{Output: "\n" + env.autopruneReply(args) + "\n\n"} // _say_block
}

func (e *Env) autopruneReply(args string) string {
	h := e.hermesHome()
	arg := strings.ToLower(strings.TrimSpace(args))
	sessions, ok := effectiveUserSection(h, "sessions")
	if !ok {
		sessions = pyval.NewMap()
	}
	state := "off"
	if autopruneOn(sessions) {
		state = "on"
	}
	managed := config.IsKeyManaged("sessions.auto_prune")
	switch arg {
	case "on", "off", "enable", "disable", "yes", "no", "later", "snooze":
		if managed {
			return "Auto-prune is " + state + ", set by your administrator; it cannot be changed here."
		}
	}
	switch arg {
	case "on", "enable", "yes":
		if autopruneDecide(h, true) {
			return "Auto-prune is on: ended sessions inactive past retention_days are deleted once a day."
		}
		return autopruneSaveFailed
	case "off", "disable", "no":
		if autopruneDecide(h, false) {
			return "Auto-prune is off and you will not be asked again. `hermes sessions prune` still works any time."
		}
		return autopruneSaveFailed
	case "later", "snooze":
		autopruneSnooze(h, time.Now())
		return "OK, I'll ask again in a week if the disk is still low."
	}
	chosen := "your setting"
	if managed {
		chosen = "set by your administrator"
	} else if _, has := sessions.Get("auto_prune"); !has {
		chosen = "default"
	}
	disk := ""
	if snap, ok := autopruneDisk(h); ok {
		low := ""
		if snap.low() {
			low = " (low)"
		}
		disk = fmt.Sprintf(" state.db %s; %s free of %s%s.", pruneGB(snap.db), pruneGB(snap.free), pruneGB(snap.total), low)
	}
	return fmt.Sprintf("Auto-prune is %s (%s), retention %d days.%s Usage: /autoprune on | off | later",
		state, chosen, retentionDays(sessions), disk)
}

// autopruneDecide is prune_advisor.decide.
func autopruneDecide(h string, enable bool) bool {
	if config.IsKeyManaged("sessions.auto_prune") {
		return false
	}
	path := filepath.Join(h, "config.yaml")
	if err := os.MkdirAll(h, 0o755); err != nil {
		return false
	}
	if err := writeConfigKey(path, "sessions.auto_prune", enable); err != nil {
		return false
	}
	_ = os.Remove(filepath.Join(h, autopruneSnoozeFile))
	sessions, ok := effectiveUserSection(h, "sessions")
	if !ok {
		return !enable
	}
	return autopruneOn(sessions) == enable
}

// autopruneSnooze is prune_advisor.snooze (utils.atomic_json_write, indent=2).
func autopruneSnooze(h string, now time.Time) {
	until := float64(now.UnixNano())/1e9 + autopruneSnoozeSecs
	body := "{\n  \"snoozed_until\": " + pyval.FloatRepr(until) + "\n}"
	path := filepath.Join(h, autopruneSnoozeFile)
	mode := os.FileMode(0o644)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	tmp, err := os.CreateTemp(h, ".auto_prune_prompt_*")
	if err != nil {
		return
	}
	_, werr := tmp.WriteString(body)
	if serr := tmp.Sync(); werr == nil {
		werr = serr
	}
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(tmp.Name(), mode)
	}
	if werr != nil || os.Rename(tmp.Name(), path) != nil {
		_ = os.Remove(tmp.Name())
	}
}
