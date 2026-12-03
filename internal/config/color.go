package config

import (
	"os"
	"syscall"
	"unsafe"
)

const (
	ColorReset  = "\033[0m"
	ColorBold   = "\033[1m"
	ColorDim    = "\033[2m"
	ColorRed    = "\033[31m"
	ColorGreen  = "\033[32m"
	ColorYellow = "\033[33m"
	ColorCyan   = "\033[36m"
)

// UseColor mirrors hermes_cli.colors.should_use_color (stdout TTY, no NO_COLOR, TERM!=dumb).
func UseColor() bool {
	if _, ok := os.LookupEnv("NO_COLOR"); ok {
		return false
	}
	if os.Getenv("TERM") == "dumb" {
		return false
	}
	return isatty(os.Stdout.Fd())
}

func isatty(fd uintptr) bool {
	var u [16]byte // enough for termios ioctl size on linux; we only care about success
	_, _, err := syscall.Syscall(syscall.SYS_IOCTL, fd, uintptr(syscall.TCGETS), uintptr(unsafe.Pointer(&u[0])))
	return err == 0
}

// Color applies ANSI codes when UseColor is true (stdout-gated, even for stderr text).
func Color(text string, codes ...string) string {
	if !UseColor() {
		return text
	}
	out := ""
	for _, c := range codes {
		out += c
	}
	return out + text + ColorReset
}
