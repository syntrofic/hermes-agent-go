package proc

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"

	"golang.org/x/sys/unix"
)

// ProcessStartTime matches gateway.status._get_process_start_time: the kernel's
// unadjusted epoch timestamp rounded to centiseconds using Python's round.
func ProcessStartTime(pid int) (uint64, error) {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return 0, err
	}
	t := kp.Proc.P_starttime
	epoch := float64(t.Sec) + float64(t.Usec)/1_000_000
	return uint64(math.RoundToEven(epoch * 100)), nil
}

func IsZombie(pid int) bool {
	const szomb = 5 // <sys/proc.h>
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	return err == nil && kp.Proc.P_stat == szomb
}

func processTable() ([]processInfo, error) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, err
	}
	uid := os.Getuid()
	out := make([]processInfo, 0, len(procs))
	for _, kp := range procs {
		if kp.Proc.P_pid <= 0 {
			continue
		}
		out = append(out, processInfo{
			pid: int(kp.Proc.P_pid), ppid: int(kp.Eproc.Ppid), pgid: int(kp.Eproc.Pgid),
			name: unix.ByteSliceToString(kp.Proc.P_comm[:]), owned: int(kp.Eproc.Ucred.Uid) == uid,
		})
	}
	return out, nil
}

// KERN_PROCARGS2 contains argc, the executable path, NUL padding, argc arguments,
// then the environment. Splitting a ps output line would lose argument boundaries.
func darwinArgs(raw []byte) ([]string, []byte) {
	if len(raw) < 4 {
		return nil, nil
	}
	argc := int(binary.NativeEndian.Uint32(raw[:4]))
	_, rest, ok := bytes.Cut(raw[4:], []byte{0})
	rest = bytes.TrimLeft(rest, "\x00")
	if !ok || argc < 1 || argc > len(rest) {
		return nil, nil
	}
	args := make([]string, 0, argc)
	for range argc {
		arg, next, ok := bytes.Cut(rest, []byte{0})
		if !ok {
			return nil, nil
		}
		args = append(args, string(arg))
		rest = next
	}
	return args, rest
}

// ProcessArgv returns a process's arguments, preserving spaces and empty arguments.
func ProcessArgv(pid int) []string {
	raw, _ := unix.SysctlRaw("kern.procargs2", pid)
	args, _ := darwinArgs(raw)
	return args
}

// ProcessEnv returns one entry from a process's initial environment.
func ProcessEnv(pid int, key string) string {
	raw, _ := unix.SysctlRaw("kern.procargs2", pid)
	_, env := darwinArgs(raw)
	return envValue(env, key)
}
