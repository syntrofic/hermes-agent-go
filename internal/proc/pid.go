package proc

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

type processInfo struct {
	pid, ppid, pgid int
	name            string
	owned           bool
}

func envValue(raw []byte, key string) string {
	prefix := []byte(key + "=")
	for len(raw) > 0 {
		entry, rest, _ := bytes.Cut(raw, []byte{0})
		if len(entry) == 0 {
			break
		}
		if value, ok := bytes.CutPrefix(entry, prefix); ok {
			return string(value)
		}
		raw = rest
	}
	return ""
}

// PidExists is pid_exists_stdlib: signal 0 succeeds or is refused with EPERM.
func PidExists(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// Descendants lists every live descendant of pid (psutil children(recursive=True)).
func Descendants(pid int) []int {
	stats, _ := processTable()
	kids := map[int][]int{}
	for _, p := range stats {
		kids[p.ppid] = append(kids[p.ppid], p.pid)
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
	stats, _ := processTable()
	for _, p := range stats {
		if p.pgid == pgid {
			out = append(out, p.pid)
		}
	}
	return out
}

// PeerPIDs lists our user's processes, excluding ourselves and our ancestors.
func PeerPIDs() []int {
	stats, _ := processTable()
	parents := make(map[int]int, len(stats))
	for _, p := range stats {
		parents[p.pid] = p.ppid
	}
	skip := map[int]bool{}
	for pid := os.Getpid(); pid > 0 && !skip[pid]; pid = parents[pid] {
		skip[pid] = true
	}
	var peers []int
	for _, p := range stats {
		if p.owned && !skip[p.pid] {
			peers = append(peers, p.pid)
		}
	}
	return peers
}

// ProcessNames reports the names of other processes, including other users'.
// An unavailable process list is an error so callers can fail closed.
func ProcessNames() ([]string, error) {
	stats, err := processTable()
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(stats))
	self := os.Getpid()
	for _, p := range stats {
		if p.pid == self {
			continue
		}
		name := p.name
		// A kernel comm may be truncated. Match psutil's argv[0] fallback.
		if len(name) >= 15 {
			if args := ProcessArgv(p.pid); len(args) > 0 {
				if base := filepath.Base(args[0]); strings.HasPrefix(base, name) {
					name = base
				}
			}
		}
		names = append(names, name)
	}
	return names, nil
}
