//go:build !linux

package meshrelay

import (
	"os"
	"os/exec"
)

func setProcAttr(cmd *exec.Cmd)           {}
func interrupt(p *os.Process)             { p.Kill() }
func stopLeftover(pidfile, binDir string) {}
