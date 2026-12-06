package proc

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// procStat returns the fields after the comm of /proc/<pid>/stat (index 0 = state).
func procStat(pid int) ([]string, error) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return nil, err
	}
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return nil, errors.New("proc: malformed stat")
	}
	return strings.Fields(s[i+1:]), nil
}

// ProcessStartTime is the process start time in clock ticks since boot (stat field 22), the
// identity fingerprint official PID-reuse guards compare.
func ProcessStartTime(pid int) (uint64, error) {
	f, err := procStat(pid)
	if err != nil {
		return 0, err
	}
	if len(f) < 20 {
		return 0, errors.New("proc: short stat")
	}
	return strconv.ParseUint(f[19], 10, 64)
}

// PidExists is pid_exists_stdlib: signal 0 succeeds or is refused with EPERM.
func PidExists(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// IsZombie is posix_is_zombie.
func IsZombie(pid int) bool {
	f, err := procStat(pid)
	return err == nil && len(f) > 0 && f[0] == "Z"
}

func allStats() map[int][]string {
	out := map[int][]string{}
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return out
	}
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		if f, err := procStat(pid); err == nil && len(f) > 3 {
			out[pid] = f
		}
	}
	return out
}

// Descendants lists every live descendant of pid (psutil children(recursive=True)).
func Descendants(pid int) []int {
	stats := allStats()
	kids := map[int][]int{}
	for p, f := range stats {
		ppid, _ := strconv.Atoi(f[1])
		kids[ppid] = append(kids[ppid], p)
	}
	var out []int
	queue := []int{pid}
	seen := map[int]bool{pid: true}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, k := range kids[cur] {
			if !seen[k] {
				seen[k] = true
				out = append(out, k)
				queue = append(queue, k)
			}
		}
	}
	return out
}

// GroupMembers lists the pids whose process group is pgid.
func GroupMembers(pgid int) []int {
	var out []int
	for p, f := range allStats() {
		if g, _ := strconv.Atoi(f[2]); g == pgid {
			out = append(out, p)
		}
	}
	return out
}
