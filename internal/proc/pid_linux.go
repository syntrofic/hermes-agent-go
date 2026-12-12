package proc

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// procStat returns the comm and the fields after it in /proc/<pid>/stat (index 0 = state).
func procStat(pid int) (string, []string, error) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return "", nil, err
	}
	s := string(b)
	start, end := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
	if start < 0 || end <= start {
		return "", nil, errors.New("proc: malformed stat")
	}
	return s[start+1 : end], strings.Fields(s[end+1:]), nil
}

// ProcessStartTime is the process start time in clock ticks since boot (stat field 22), the
// identity fingerprint official PID-reuse guards compare.
func ProcessStartTime(pid int) (uint64, error) {
	_, f, err := procStat(pid)
	if err != nil {
		return 0, err
	}
	if len(f) < 20 {
		return 0, errors.New("proc: short stat")
	}
	return strconv.ParseUint(f[19], 10, 64)
}

// IsZombie is posix_is_zombie.
func IsZombie(pid int) bool {
	_, f, err := procStat(pid)
	return err == nil && len(f) > 0 && f[0] == "Z"
}

func processTable() ([]processInfo, error) {
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	uid := os.Getuid()
	var out []processInfo
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		name, f, err := procStat(pid)
		if err != nil || len(f) < 3 {
			continue
		}
		ppid, _ := strconv.Atoi(f[1])
		pgid, _ := strconv.Atoi(f[2])
		var st syscall.Stat_t
		owned := syscall.Stat("/proc/"+e.Name(), &st) == nil && int(st.Uid) == uid
		out = append(out, processInfo{pid, ppid, pgid, name, owned})
	}
	return out, nil
}

// ProcessArgv returns a process's arguments, preserving spaces and empty arguments.
func ProcessArgv(pid int) []string {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil || len(raw) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00")
}

// ProcessEnv returns one entry from a process's initial environment.
func ProcessEnv(pid int, key string) string {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/environ")
	if err != nil {
		return ""
	}
	return envValue(raw, key)
}
