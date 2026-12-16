//go:build !windows

package mumble

import (
	"os"
	"syscall"
)

// interrupt asks the Mumble server or the link to shut down gracefully.
func interrupt(p *os.Process) { p.Signal(syscall.SIGTERM) }
