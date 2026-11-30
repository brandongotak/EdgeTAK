//go:build !linux && !darwin && !windows

package llamacpp

import (
	"os"
	"os/exec"
)

func setProcAttr(cmd *exec.Cmd)           {}
func afterStart(p *os.Process)            {}
func stopLeftover(pidfile, binDir string) {}
func interrupt(p *os.Process)             { p.Kill() }
func freeBytes(dir string) (uint64, bool) { return 0, false }

// systemMemAvailable: not measured here (the page warns instead).
func systemMemAvailable() (uint64, bool) { return 0, false }
