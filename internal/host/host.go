// Package host covers the process, file-lock and sysctl facts about the Mac
// that the VM manager needs. The manager depends on the Host interface, so
// tests can substitute a fake.
package host

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"syscall"
)

// Process is a running process and its command line.
type Process struct {
	PID     int
	Command string
}

// Host is what the manager needs to know about the machine.
type Host interface {
	// FindProcesses returns processes whose command line contains substr.
	FindProcesses(substr string) []Process
	// Command returns a process's command line, or "" when it is gone.
	Command(pid int) string
	// Usage returns a process's CPU percentage and resident memory in bytes.
	Usage(pid int) (cpu float64, rss uint64, err error)
	// Holders returns the PIDs that have any of the files open.
	Holders(paths []string) []int
	// Locked reports whether any of the files is held by an exclusive lock.
	Locked(paths []string) bool
	// Signal sends a signal to a process.
	Signal(pid int, sig syscall.Signal) error
	// CPUs and MemBytes are the host's totals.
	CPUs() int
	MemBytes() uint64
}

// System is the real implementation, backed by ps, pgrep, lsof and sysctl.
type System struct{}

func output(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	return out.String(), err
}

func (System) FindProcesses(substr string) []Process {
	out, err := output("pgrep", "-f", substr)
	if err != nil {
		return nil
	}
	var procs []Process
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		pid, err := strconv.Atoi(strings.TrimSpace(sc.Text()))
		if err != nil {
			continue
		}
		if cmd := (System{}).Command(pid); strings.Contains(cmd, substr) {
			procs = append(procs, Process{PID: pid, Command: cmd})
		}
	}
	return procs
}

func (System) Command(pid int) string {
	out, err := output("ps", "-p", strconv.Itoa(pid), "-o", "command=")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func (System) Usage(pid int) (float64, uint64, error) {
	out, err := output("ps", "-p", strconv.Itoa(pid), "-o", "%cpu=", "-o", "rss=")
	if err != nil {
		return 0, 0, err
	}
	fields := strings.Fields(out)
	if len(fields) != 2 {
		return 0, 0, fmt.Errorf("unexpected ps output %q", out)
	}
	cpu, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0, 0, err
	}
	rssKiB, err := strconv.ParseUint(fields[1], 10, 64)
	if err != nil {
		return 0, 0, err
	}
	return cpu, rssKiB * 1024, nil
}

func (System) Holders(paths []string) []int {
	if len(paths) == 0 {
		return nil
	}
	out, _ := output("lsof", append([]string{"-t"}, paths...)...)
	seen := map[int]bool{}
	var pids []int
	for _, line := range strings.Fields(out) {
		pid, err := strconv.Atoi(line)
		if err == nil && !seen[pid] {
			seen[pid] = true
			pids = append(pids, pid)
		}
	}
	sort.Ints(pids)
	return pids
}

// Locked probes each file with a non-blocking exclusive flock. Probing takes
// the lock briefly, so it must not run against a VM that is still starting.
func (System) Locked(paths []string) bool {
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		}
		f.Close()
		if err != nil {
			return true
		}
	}
	return false
}

func (System) Signal(pid int, sig syscall.Signal) error {
	return syscall.Kill(pid, sig)
}

func sysctl(key string) (string, error) {
	out, err := output("sysctl", "-n", key)
	return strings.TrimSpace(out), err
}

func (System) CPUs() int {
	s, err := sysctl("hw.ncpu")
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(s)
	return n
}

func (System) MemBytes() uint64 {
	s, err := sysctl("hw.memsize")
	if err != nil {
		return 0
	}
	n, _ := strconv.ParseUint(s, 10, 64)
	return n
}
