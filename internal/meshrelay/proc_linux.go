package meshrelay

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// setProcAttr sets nothing: Pdeathsig fires when the starting thread exits,
// not EdgeTAK. A MeshRelay left behind by a killed EdgeTAK is stopped at the
// next start instead (stopLeftover).
func setProcAttr(cmd *exec.Cmd) {}

func interrupt(p *os.Process) { p.Signal(syscall.SIGTERM) }

// stopLeftover ends a MeshRelay an earlier EdgeTAK started (it crashed or was
// killed without its service), which would still hold the phone port.
func stopLeftover(pidfile, binDir string) {
	b, err := os.ReadFile(pidfile)
	if err != nil {
		return
	}
	os.Remove(pidfile)
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 1 {
		return
	}
	exe, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe")
	if err != nil || !strings.HasPrefix(exe, binDir) {
		return
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return
	}
	p.Signal(syscall.SIGTERM)
	for i := 0; i < 100; i++ {
		if _, err := os.Stat("/proc/" + strconv.Itoa(pid)); err != nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	p.Kill()
}
