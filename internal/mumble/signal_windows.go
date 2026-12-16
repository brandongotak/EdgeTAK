//go:build windows

package mumble

import "os"

// interrupt stops the Mumble server; Windows has no SIGTERM for child processes.
func interrupt(p *os.Process) { p.Kill() }
