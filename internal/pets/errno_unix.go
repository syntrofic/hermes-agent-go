package pets

import (
	"errors"
	"os"
	"syscall"
)

func errnoOf(se *os.SyscallError) int {
	var en syscall.Errno
	if errors.As(se.Err, &en) {
		return int(en)
	}
	return 0
}
