package slash

import "syscall"

func statBlockSize(fs *syscall.Statfs_t) int64 { return int64(fs.Frsize) }
