//go:build !darwin && !linux && !freebsd && !netbsd && !openbsd && !dragonfly

package store

import (
	"errors"
	"os"
)

func sharedRecoveryFS(string, string) (bool, error) {
	return false, errors.New("cannot compare recovery filesystems")
}
func lockRecoveryHome(string) (*os.File, error) {
	return nil, errors.New("cannot reserve the gateway profile")
}

func crossVMFS(string) bool          { return false }
func FreeDisk(string) (int64, error) { return 0, errors.New("disk headroom unavailable") }
