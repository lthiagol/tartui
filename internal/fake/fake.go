// Package fake is an in-memory stand-in for the tart CLI, the host process
// table, and the clock. It reproduces the behaviour the manager relies on:
// a VM that is running holds its disk image through a Virtualization
// service; stopping it normally releases the image, but a leftover service
// keeps the lock and makes the next start fail.
//
// Nothing here touches Tart or launches processes. Only the VM directories
// and log files are real files, in a directory the caller provides.
package fake

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"tartui/internal/config"
	"tartui/internal/host"
	"tartui/internal/manager"
	"tartui/internal/tart"
)

const vzCommand = "/System/Library/Frameworks/Virtualization.framework/com.apple.Virtualization.VirtualMachine"

// VM is a fake Tart VM. State is what tart reports: "running", "stopped" or
// "paused" (a suspended VM).
type VM struct {
	Name     string
	State    string
	OS       string
	CPUs     int
	MemBytes uint64
	// LeaveService makes a stop leave the Virtualization service behind,
	// keeping the disk lock: the stale-lock case.
	LeaveService bool
	// FailStarts is how many upcoming starts fail without taking the lock,
	// as when Virtualization refuses the VM.
	FailStarts int
	// BootStalls makes a start leave its "tart run" process up without the
	// VM ever reaching running, as a slow or stuck boot does.
	BootStalls bool
}

// Env is the whole fake world: VMs, host processes, lock holders and time.
type Env struct {
	Home     string // stands in for TART_HOME
	VMs      map[string]*VM
	Calls    []string
	CPUCount int
	Mem      uint64

	now     time.Time
	procs   map[int]string // pid -> command line
	vzImage map[int]string // Virtualization service pid -> disk image it holds
	nextPID int
	runPID  map[string]int // VM name -> pid of its "tart run" process
	Slept   time.Duration
}

// New returns an environment whose VM directories live under home.
func New(home string) *Env {
	return &Env{
		Home:     home,
		VMs:      map[string]*VM{},
		CPUCount: 8,
		Mem:      16 << 30,
		now:      time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		procs:    map[int]string{},
		vzImage:  map[int]string{},
		runPID:   map[string]int{},
		nextPID:  1000,
	}
}

// AddVM registers a VM and creates its directory, config and disk image.
func (e *Env) AddVM(vm VM) *VM {
	if vm.OS == "" {
		vm.OS = "darwin"
	}
	v := &vm
	e.VMs[v.Name] = v
	dir := e.VMDir(v.Name)
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "disk.img"), []byte{}, 0o644)
	return v
}

func (e *Env) image(name string) string {
	return filepath.Join(e.VMDir(name), "disk.img")
}

func (e *Env) VMDir(name string) string {
	return filepath.Join(e.Home, "vms", name)
}

func (e *Env) call(format string, args ...any) {
	e.Calls = append(e.Calls, fmt.Sprintf(format, args...))
}

func (e *Env) vm(name string) (*VM, error) {
	v, ok := e.VMs[name]
	if !ok {
		return nil, fmt.Errorf("VM not found: %s", name)
	}
	return v, nil
}

func (e *Env) spawn(command string) int {
	e.nextPID++
	e.procs[e.nextPID] = command
	return e.nextPID
}

func (e *Env) killProc(pid int) {
	delete(e.procs, pid)
	delete(e.vzImage, pid)
}

// releaseVM ends a VM's processes. The Virtualization service goes too,
// unless leave is set.
func (e *Env) releaseVM(name string, leave bool) {
	if pid, ok := e.runPID[name]; ok {
		e.killProc(pid)
		delete(e.runPID, name)
	}
	if leave {
		return
	}
	for pid, img := range e.vzImage {
		if img == e.image(name) {
			e.killProc(pid)
		}
	}
}

// ---- Tart ----

// Tart returns the fake tart CLI.
func (e *Env) Tart() manager.TartAPI { return tartFake{e} }

type tartFake struct{ e *Env }

func (t tartFake) List() ([]tart.VM, error) {
	t.e.call("list")
	names := make([]string, 0, len(t.e.VMs))
	for n := range t.e.VMs {
		names = append(names, n)
	}
	sort.Strings(names)
	var out []tart.VM
	for _, n := range names {
		v := t.e.VMs[n]
		out = append(out, tart.VM{Name: n, State: v.State, CPUs: v.CPUs, MemBytes: v.MemBytes})
	}
	return out, nil
}

func (t tartFake) GuestOS(name string) (string, error) {
	t.e.call("get %s", name)
	v, err := t.e.vm(name)
	if err != nil {
		return "", err
	}
	return v.OS, nil
}

func (t tartFake) Run(name string, opts tart.RunOptions, logPath string) error {
	e := t.e
	args := []string{"run"}
	if opts.Headless {
		args = append(args, "--no-graphics")
	}
	if opts.BridgedIface != "" {
		args = append(args, "--net-bridged="+opts.BridgedIface)
	}
	args = append(args, name)
	e.call("%s", strings.Join(args, " "))

	v, err := e.vm(name)
	if err != nil {
		return err
	}
	appendLog := func(s string) {
		_ = os.MkdirAll(filepath.Dir(logPath), 0o755)
		f, _ := os.OpenFile(logPath, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o644)
		if f != nil {
			fmt.Fprintln(f, s)
			f.Close()
		}
	}
	if v.FailStarts > 0 {
		v.FailStarts--
		appendLog("The virtual machine failed to start.")
		return nil
	}
	if e.lockedBy(e.image(name)) {
		appendLog("Error Domain=VZErrorDomain Code=2 \"The virtual machine failed to start.\"")
		return nil
	}
	cmd := "tart " + strings.Join(args, " ")
	if v.BootStalls {
		e.runPID[name] = e.spawn(cmd)
		return nil
	}
	v.State = "running"
	e.runPID[name] = e.spawn(cmd)
	pid := e.spawn(vzCommand)
	e.vzImage[pid] = e.image(name)
	return nil
}

func (t tartFake) Set(name string, cpus int, memMiB uint64) error {
	t.e.call("set %s --cpu %d --memory %d", name, cpus, memMiB)
	v, err := t.e.vm(name)
	if err != nil {
		return err
	}
	if v.State == "running" {
		return fmt.Errorf("VM is running")
	}
	v.CPUs = cpus
	v.MemBytes = memMiB << 20
	return nil
}

func (t tartFake) Stop(name string, timeoutSec int) error {
	t.e.call("stop --timeout %d %s", timeoutSec, name)
	v, err := t.e.vm(name)
	if err != nil {
		return err
	}
	v.State = "stopped"
	t.e.releaseVM(name, v.LeaveService)
	return nil
}

func (t tartFake) Suspend(name string) error {
	t.e.call("suspend %s", name)
	v, err := t.e.vm(name)
	if err != nil {
		return err
	}
	v.State = "paused"
	t.e.releaseVM(name, false)
	return nil
}

func (t tartFake) Resources(name string) (int, uint64, bool) {
	v, ok := t.e.VMs[name]
	if !ok || v.CPUs == 0 {
		return 0, 0, false
	}
	return v.CPUs, v.MemBytes, true
}

func (t tartFake) VMDir(name string) string { return t.e.VMDir(name) }

// ---- host ----

// Host returns the fake host process table and lock state.
func (e *Env) Host() *hostFake { return &hostFake{e} }

type hostFake struct{ e *Env }

// lockedBy reports whether a Virtualization service holds the image.
func (e *Env) lockedBy(img string) bool {
	for _, i := range e.vzImage {
		if i == img {
			return true
		}
	}
	return false
}

func (h *hostFake) FindProcesses(substr string) []host.Process {
	var out []host.Process
	for pid, cmd := range h.e.procs {
		if strings.Contains(cmd, substr) {
			out = append(out, host.Process{PID: pid, Command: cmd})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PID < out[j].PID })
	return out
}

func (h *hostFake) Command(pid int) string { return h.e.procs[pid] }

func (h *hostFake) Usage(pid int) (float64, uint64, error) {
	if _, ok := h.e.vzImage[pid]; !ok {
		return 0, 0, fmt.Errorf("no process %d", pid)
	}
	return 12.5, 2 << 30, nil
}

func (h *hostFake) Holders(paths []string) []int {
	var out []int
	for pid, img := range h.e.vzImage {
		for _, p := range paths {
			if p == img {
				out = append(out, pid)
				break
			}
		}
	}
	sort.Ints(out)
	return out
}

func (h *hostFake) Locked(paths []string) bool {
	return len(h.Holders(paths)) > 0
}

func (h *hostFake) Signal(pid int, sig syscall.Signal) error {
	h.e.call("signal %d %d", pid, sig)
	if _, ok := h.e.vzImage[pid]; !ok {
		return fmt.Errorf("no process %d", pid)
	}
	h.e.killProc(pid)
	return nil
}

func (h *hostFake) CPUs() int        { return h.e.CPUCount }
func (h *hostFake) MemBytes() uint64 { return h.e.Mem }

// ---- clock ----

func (e *Env) Now() time.Time { return e.now }

// Sleep advances the fake clock without waiting.
func (e *Env) Sleep(d time.Duration) {
	e.now = e.now.Add(d)
	e.Slept += d
}

// ---- wiring ----

// Manager returns a manager wired to this environment. Settings and logs go
// to the given directories.
func (e *Env) Manager(configDir, logDir string) *manager.Manager {
	return &manager.Manager{
		Tart:            e.Tart(),
		Host:            e.Host(),
		Store:           config.Store{Dir: configDir},
		Clock:           e,
		LogDir:          logDir,
		NetBridged:      "en0",
		ShutdownTimeout: 60,
		StartTimeout:    45,
		StartGrace:      10,
	}
}

// HoldImage makes a Virtualization service hold the VM's disk image, as a
// leftover from a dead VM does. It returns the service's pid.
func (e *Env) HoldImage(name string) int {
	pid := e.spawn(vzCommand)
	e.vzImage[pid] = e.image(name)
	return pid
}
