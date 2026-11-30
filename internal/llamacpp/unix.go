//go:build linux || darwin

package llamacpp

import (
	"os"
	"syscall"
)

func interrupt(p *os.Process) { p.Signal(syscall.SIGTERM) }

func freeBytes(dir string) (uint64, bool) {
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) != nil {
		return 0, false
	}
	return uint64(st.Bavail) * uint64(st.Bsize), true
}
