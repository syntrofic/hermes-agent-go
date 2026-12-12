package hostfacts

import "golang.org/x/sys/unix"

func nativeCPU() (string, string) { return "", "" }
func nativeRAM() *uint64          { return nil }
func translatedARM() bool         { return false }
func kernelRelease() string {
	var u unix.Utsname
	if unix.Uname(&u) != nil {
		return ""
	}
	return unix.ByteSliceToString(u.Release[:])
}
