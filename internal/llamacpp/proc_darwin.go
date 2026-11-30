package llamacpp

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func setProcAttr(cmd *exec.Cmd) {}

// afterStart lowers the server's priority so EdgeTAK stays responsive.
func afterStart(p *os.Process) { syscall.Setpriority(syscall.PRIO_PROCESS, p.Pid, 10) }

// stopLeftover ends a llama-server an earlier EdgeTAK started and left
// running.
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
	out, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "comm=").Output()
	if err != nil || !strings.HasPrefix(strings.TrimSpace(string(out)), binDir) {
		return
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return
	}
	p.Signal(syscall.SIGTERM)
	time.Sleep(3 * time.Second)
	p.Kill()
}

// systemMemAvailable: not measured here (the page warns instead).
func systemMemAvailable() (uint64, bool) { return 0, false }
