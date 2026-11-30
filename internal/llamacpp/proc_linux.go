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

// afterStart lowers the server's priority so EdgeTAK stays responsive, but
// only outside a system-call filter: the EdgeTAK service's systemd sandbox
// forbids setpriority and would stop EdgeTAK for trying (there the thread
// count, one less than the CPUs, keeps a core free instead).
func afterStart(p *os.Process) {
	// If memory runs out anyway, the kernel stops llama-server first,
	// not EdgeTAK (raising a child's score needs no privilege).
	os.WriteFile("/proc/"+strconv.Itoa(p.Pid)+"/oom_score_adj", []byte("1000"), 0)
	if seccomped() {
		return
	}
	syscall.Setpriority(syscall.PRIO_PROCESS, p.Pid, 10)
}

func systemMemAvailable() (uint64, bool) {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, false
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "MemAvailable:"); ok {
			n, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(v), " kB"), 10, 64)
			return n * 1024, err == nil
		}
	}
	return 0, false
}

func seccomped() bool {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return true
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "Seccomp:"); ok {
			return strings.TrimSpace(v) != "0"
		}
	}
	return true
}

// stopLeftover ends a llama-server an earlier EdgeTAK started (it crashed
// or was killed without its service) that is still holding memory.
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
