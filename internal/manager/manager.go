// Package manager starts, stops, suspends and resizes Tart VMs and recovers
// the stale disk locks that a dead VM leaves behind. It talks to Tart and to
// the host only through the TartAPI and host.Host interfaces, so tests run
// against fakes.
package manager

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"tartui/internal/config"
	"tartui/internal/host"
	"tartui/internal/tart"
)

// TartAPI is the part of the tart CLI the manager uses. *tart.Client implements it.
type TartAPI interface {
	List() ([]tart.VM, error)
	GuestOS(name string) (string, error)
	Run(name string, opts tart.RunOptions, logPath string) error
	Set(name string, cpus int, memMiB uint64) error
	Stop(name string, timeoutSec int) error
	Suspend(name string) error
	Resources(name string) (int, uint64, bool)
	VMDir(name string) string
}

// Clock lets tests skip real waiting.
type Clock interface {
	Now() time.Time
	Sleep(d time.Duration)
}

// RealClock is the wall clock.
type RealClock struct{}

func (RealClock) Now() time.Time        { return time.Now() }
func (RealClock) Sleep(d time.Duration) { time.Sleep(d) }

const (
	virtualizationMarker = "com.apple.Virtualization.VirtualMachine"
	startFailurePattern  = "The virtual machine failed to start"
	vzErrorPattern       = "Error Domain=VZErrorDomain"
	gib                  = 1 << 30
	mib                  = 1 << 20
)

var (
	errLogFailure = errors.New("tart gave up on the VM")
	errTimeout    = errors.New("timed out")
)

// Manager holds the dependencies and settings every VM operation needs.
type Manager struct {
	Tart  TartAPI
	Host  host.Host
	Store config.Store
	Clock Clock
	// LogDir holds <vm>.log, one per VM.
	LogDir string
	// NetBridged is the interface VMs are bridged onto; empty means Tart's NAT.
	NetBridged string
	// Timeouts, in seconds.
	ShutdownTimeout int
	StartTimeout    int
	StartGrace      int
	// Say receives progress and warning lines for the user. May be nil.
	Say func(msg string)
}

// VMInfo is a VM with its state normalised ("paused" becomes "suspended").
type VMInfo struct {
	Name     string
	State    string
	CPUs     int
	MemBytes uint64
}

// Resources is "2 vCPU · 4 GiB", or "" when unknown.
func (v VMInfo) Resources() string {
	return ResourceLabel(v.CPUs, v.MemBytes)
}

// ResourceLabel formats a CPU count and memory size, or "" when unknown.
func ResourceLabel(cpus int, mem uint64) string {
	if cpus == 0 || mem == 0 {
		return ""
	}
	return fmt.Sprintf("%d vCPU · %s", cpus, FormatBytes(mem))
}

// FormatBytes renders a byte count as "4 GiB", "1.5 GiB" or "512 MiB".
func FormatBytes(b uint64) string {
	if b == 0 || b >= gib {
		if b%gib == 0 {
			return fmt.Sprintf("%d GiB", b/gib)
		}
		return fmt.Sprintf("%.1f GiB", float64(b)/gib)
	}
	return fmt.Sprintf("%d MiB", b/mib)
}

func normalizeState(s string) string {
	if s == "paused" {
		return "suspended"
	}
	return s
}

func (m *Manager) say(msg string) {
	if m.Say != nil {
		m.Say(msg)
	}
}

func (m *Manager) sleep(secs int) {
	m.Clock.Sleep(time.Duration(secs) * time.Second)
}

// List returns every local VM.
func (m *Manager) List() ([]VMInfo, error) {
	vms, err := m.Tart.List()
	if err != nil {
		return nil, err
	}
	out := make([]VMInfo, 0, len(vms))
	for _, v := range vms {
		out = append(out, VMInfo{Name: v.Name, State: normalizeState(v.State), CPUs: v.CPUs, MemBytes: v.MemBytes})
	}
	return out, nil
}

// State returns a VM's normalised state, or an error when it does not exist.
func (m *Manager) State(name string) (string, error) {
	vms, err := m.List()
	if err != nil {
		return "", err
	}
	for _, v := range vms {
		if v.Name == name {
			return v.State, nil
		}
	}
	return "", fmt.Errorf("no VM named %s", name)
}

// ---- disk locks ----

func (m *Manager) diskImages(name string) []string {
	imgs, _ := filepath.Glob(filepath.Join(m.Tart.VMDir(name), "*.img"))
	return imgs
}

func (m *Manager) imageLocked(name string) bool {
	imgs := m.diskImages(name)
	return len(imgs) > 0 && m.Host.Locked(imgs)
}

func (m *Manager) isVZ(pid int) bool {
	return strings.HasSuffix(m.Host.Command(pid), virtualizationMarker)
}

// vzPID is the Virtualization service holding this VM's disk image.
func (m *Manager) vzPID(name string) (int, bool) {
	for _, pid := range m.Host.Holders(m.diskImages(name)) {
		if m.isVZ(pid) {
			return pid, true
		}
	}
	return 0, false
}

// DiskSummary describes a VM's disk for the doctor command.
func (m *Manager) DiskSummary(name string) string {
	imgs := m.diskImages(name)
	if len(imgs) == 0 {
		return "no disk"
	}
	var labels []string
	for _, pid := range m.Host.Holders(imgs) {
		if m.isVZ(pid) {
			labels = append(labels, fmt.Sprintf("%d(vz)", pid))
		} else {
			labels = append(labels, fmt.Sprint(pid))
		}
	}
	if len(labels) == 0 {
		return "free"
	}
	return "in use by: " + strings.Join(labels, " ")
}

// VZServices lists the running Virtualization services.
func (m *Manager) VZServices() []host.Process {
	var out []host.Process
	for _, p := range m.Host.FindProcesses(virtualizationMarker) {
		if strings.HasSuffix(p.Command, virtualizationMarker) {
			out = append(out, p)
		}
	}
	return out
}

// releaseDiskLock clears a stale lock left by a dead VM: it asks Tart to stop
// the VM, then terminates the leftover Virtualization service that still
// holds the image. Returns false when there was nothing to clear.
func (m *Manager) releaseDiskLock(name string) bool {
	imgs := m.diskImages(name)
	if len(imgs) == 0 || !m.Host.Locked(imgs) {
		return false
	}
	_ = m.Tart.Stop(name, m.ShutdownTimeout)

	for _, pid := range m.Host.Holders(imgs) {
		if m.isVZ(pid) {
			m.say(fmt.Sprintf("Killing leftover Virtualization service (pid %d) holding the disk lock.", pid))
			_ = m.Host.Signal(pid, syscall.SIGTERM)
		}
	}
	for i := 0; i < 10 && m.imageLocked(name); i++ {
		m.sleep(1)
	}
	for _, pid := range m.Host.Holders(imgs) {
		if m.isVZ(pid) {
			_ = m.Host.Signal(pid, syscall.SIGKILL)
		}
	}

	// A killed service can leave a control socket behind; Tart would then
	// refuse to start the VM because it thinks it is still running.
	if s, err := m.State(name); err != nil || s != "running" {
		_ = os.Remove(filepath.Join(m.Tart.VMDir(name), "control.sock"))
	}

	for i := 0; i < 20; i++ {
		if !m.Host.Locked(imgs) {
			return true
		}
		m.Clock.Sleep(500 * time.Millisecond)
	}
	return false
}

func (m *Manager) waitForDiskUnlock(name string, secs int) bool {
	for i := 0; i < secs; i++ {
		if !m.imageLocked(name) {
			return true
		}
		m.sleep(1)
	}
	return false
}

// ---- processes and logs ----

// runAlive reports whether a "tart run" process for this VM is alive. The VM
// name is the last word of the command line.
func (m *Manager) runAlive(name string) bool {
	for _, p := range m.Host.FindProcesses("tart run") {
		fields := strings.Fields(p.Command)
		if len(fields) > 0 && fields[len(fields)-1] == name {
			return true
		}
	}
	return false
}

func logReportsFailure(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return bytes.Contains(data, []byte(startFailurePattern)) || bytes.Contains(data, []byte(vzErrorPattern))
}

func rotateLog(path string) {
	if _, err := os.Stat(path); err == nil {
		_ = os.Rename(path, path+".1")
	}
}

// startFailureReason is a one-line explanation of why a start failed.
func (m *Manager) startFailureReason(name, logPath string) string {
	if _, err := os.Stat(logPath); err != nil {
		return ""
	}
	if m.imageLocked(name) {
		return "the disk image is locked by a leftover process"
	}
	if logReportsFailure(logPath) {
		return "Virtualization.framework refused to start the VM"
	}
	data, _ := os.ReadFile(logPath)
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) > 2 {
		lines = lines[len(lines)-2:]
	}
	return strings.TrimSpace(strings.Join(lines, " "))
}

// waitFor polls until the VM reaches want, for at most secs seconds. When
// logPath shows that Tart gave up, it stops early. Before graceUntil the state
// is not queried while the VM process is still up: querying attaches the disk
// images and can take the lock a starting VM needs.
func (m *Manager) waitFor(name, want string, secs int, logPath string, graceUntil time.Time) error {
	for i := 0; i < secs; i++ {
		if logPath != "" && logReportsFailure(logPath) {
			return errLogFailure
		}
		if m.Clock.Now().Before(graceUntil) && m.runAlive(name) {
			m.sleep(1)
			continue
		}
		if s, err := m.State(name); err == nil && s == want {
			return nil
		}
		m.sleep(1)
	}
	return errTimeout
}

// ---- operations ----

// Start boots a VM in the given display mode ("headless" or "window").
func (m *Manager) Start(name, mode string) error {
	if s, err := m.State(name); err == nil && s == "running" {
		_ = m.waitFor(name, "stopped", 15, "", time.Time{})
		if s, _ := m.State(name); s == "running" {
			m.say(name + " is already running.")
			return nil
		}
	}

	opts := tart.RunOptions{Headless: mode == "headless", BridgedIface: m.NetBridged}
	logPath := filepath.Join(m.LogDir, name+".log")
	if err := os.MkdirAll(m.LogDir, 0o755); err != nil {
		return err
	}

	for attempt := 1; attempt <= 2; attempt++ {
		rotateLog(logPath)
		if err := m.Tart.Run(name, opts, logPath); err != nil {
			return err
		}
		_ = m.Store.SetMode(name, mode)

		grace := m.Clock.Now().Add(time.Duration(m.StartGrace) * time.Second)
		if err := m.waitFor(name, "running", m.StartTimeout, logPath, grace); err == nil {
			return nil
		}

		if attempt == 1 {
			if m.imageLocked(name) {
				m.say(name + " could not start: its disk image is still locked by a leftover process.")
				if m.releaseDiskLock(name) {
					m.say("Cleared the stale lock, retrying...")
					continue
				}
				m.say("Could not clear the lock. Run 'tartui doctor' to inspect it.")
			} else {
				// A slow cold boot is not a dead VM: give the process a moment
				// to exit before deciding it failed.
				for i := 0; i < 5 && m.runAlive(name); i++ {
					m.sleep(1)
				}
				if m.runAlive(name) {
					m.say(name + " has not reached 'running' yet, but its tart process is still up.")
					m.say("It may still be booting: check again with Refresh. See " + logPath)
					return fmt.Errorf("%s is still starting", name)
				}
				m.say(name + " did not start. Retrying once...")
				m.sleep(5)
				continue
			}
		}

		m.say(name + " did not reach 'running'.")
		if reason := m.startFailureReason(name, logPath); reason != "" {
			m.say("Reason: " + reason)
		}
		m.say("See " + logPath)
		return fmt.Errorf("%s did not reach 'running'", name)
	}
	return fmt.Errorf("%s did not start", name)
}

// Stop shuts a VM down gracefully. state is the VM's state before the call:
// a stopped VM gets a short timeout.
func (m *Manager) Stop(name, state string) error {
	timeout := m.ShutdownTimeout
	if state != "running" {
		timeout = 5
	}
	if err := m.Tart.Stop(name, timeout); err != nil {
		return err
	}
	if err := m.waitFor(name, "stopped", 15, "", time.Time{}); err != nil {
		return fmt.Errorf("%s did not reach 'stopped'", name)
	}
	if !m.waitForDiskUnlock(name, 10) {
		m.say(name + " still holds its disk lock.")
	}
	return nil
}

// ForceKill stops a VM at once, without giving the guest a chance to shut down.
func (m *Manager) ForceKill(name string) error {
	return m.Tart.Stop(name, 0)
}

// ApplyProfile sets a stopped VM's vCPUs and memory to the profile's, when
// they differ, and remembers the profile as the VM's last one.
func (m *Manager) ApplyProfile(name, profile string) error {
	profiles, _ := m.Store.Profiles()
	var p *config.Profile
	for i := range profiles {
		if profiles[i].Name == profile {
			p = &profiles[i]
		}
	}
	if p == nil {
		return fmt.Errorf("unknown profile '%s'", profile)
	}
	curCPUs, curMem, known := m.Tart.Resources(name)
	if !known || curCPUs != p.CPUs || curMem != p.MemBytes() {
		if err := m.Tart.Set(name, p.CPUs, p.MemBytes()/mib); err != nil {
			return fmt.Errorf("could not apply profile '%s' to %s: %w", profile, name, err)
		}
		from := "unknown"
		if known {
			from = ResourceLabel(curCPUs, curMem)
		}
		m.say(fmt.Sprintf("%s: %s → %s", name, from, ResourceLabel(p.CPUs, p.MemBytes())))
	}
	_ = m.Store.SetLastProfile(name, profile)
	return nil
}

// Profiles returns the resource profiles and any problems found reading them.
func (m *Manager) Profiles() ([]config.Profile, []string) {
	return m.Store.Profiles()
}

// DefaultProfile is the profile the picker preselects for a VM, and why:
// the one it was last booted with ("last used"), else the one matching its
// current size ("current size"), else small ("default").
func (m *Manager) DefaultProfile(name string, profiles []config.Profile) (string, string) {
	if last, ok := m.Store.LastProfile(name); ok {
		for _, p := range profiles {
			if p.Name == last {
				return last, "last used"
			}
		}
	}
	if cpus, mem, ok := m.Tart.Resources(name); ok {
		for _, p := range profiles {
			if p.CPUs == cpus && p.MemBytes() == mem {
				return p.Name, "current size"
			}
		}
	}
	for _, p := range profiles {
		if p.Name == config.DefaultProfile {
			return p.Name, "default"
		}
	}
	return profiles[0].Name, "default"
}

// Budget is how much of the host the running VMs plus a new boot would take.
type Budget struct {
	UsedCPUs int
	UsedMem  uint64
	HostCPUs int
	HostMem  uint64
	Over     bool
}

// CPUTotal is a host CPU count, or "unknown" when it could not be read.
func CPUTotal(n int) string {
	if n == 0 {
		return "unknown"
	}
	return strconv.Itoa(n)
}

// MemTotal is a host memory size, or "unknown" when it could not be read.
func MemTotal(b uint64) string {
	if b == 0 {
		return "unknown"
	}
	return FormatBytes(b)
}

// Message is the warning shown when Over is set.
func (b Budget) Message() string {
	return fmt.Sprintf("Running VMs would get %d of %s CPUs and %s of %s memory.",
		b.UsedCPUs, CPUTotal(b.HostCPUs), FormatBytes(b.UsedMem), MemTotal(b.HostMem))
}

// CheckBudget reports whether booting name with cpus and mem would exceed
// the host's CPUs minus two, or 75% of its memory. It never reports an
// overrun while either host total is unknown (0).
func (m *Manager) CheckBudget(name string, cpus int, mem uint64) (Budget, error) {
	vms, err := m.List()
	if err != nil {
		return Budget{}, err
	}
	b := Budget{UsedCPUs: cpus, UsedMem: mem, HostCPUs: m.Host.CPUs(), HostMem: m.Host.MemBytes()}
	for _, v := range vms {
		if v.Name == name || v.State != "running" || v.CPUs == 0 {
			continue
		}
		b.UsedCPUs += v.CPUs
		b.UsedMem += v.MemBytes
	}
	if b.HostCPUs > 0 && b.HostMem > 0 {
		b.Over = b.UsedCPUs > b.HostCPUs-2 || b.UsedMem*4 > b.HostMem*3
	}
	return b, nil
}

// SuspendWarnings lists what to know before suspending: Tart can only
// resume macOS guests.
func (m *Manager) SuspendWarnings(name string) []string {
	osName, err := m.Tart.GuestOS(name)
	if err != nil {
		return []string{fmt.Sprintf("Could not determine %s's guest OS: resume only works for macOS guests.", name)}
	}
	if osName != "darwin" {
		return []string{
			fmt.Sprintf("Tart cannot resume a suspended %s VM: snapshot restore is macOS-only.", osName),
			"Suspending still stops the VM cleanly, but the snapshot cannot be resumed.",
		}
	}
	return nil
}

// Suspend snapshots a running VM and waits until it is suspended.
func (m *Manager) Suspend(name string) error {
	if err := m.Tart.Suspend(name); err != nil {
		return err
	}
	if err := m.waitFor(name, "suspended", 15, "", time.Time{}); err != nil {
		st, _ := m.State(name)
		if st == "" {
			st = "unknown"
		}
		return fmt.Errorf("suspend did not take effect (status: %s)", st)
	}
	return nil
}

// CheckResume returns an error when a VM's suspended state cannot be restored.
func (m *Manager) CheckResume(name string) error {
	osName, err := m.Tart.GuestOS(name)
	if err != nil {
		return fmt.Errorf("could not determine %s's guest OS (tart get failed)", name)
	}
	if osName != "darwin" {
		return fmt.Errorf("this VM is a %s guest: Tart cannot restore its snapshot. Use Stop to shut it down (the snapshot is discarded)", osName)
	}
	return nil
}

// SavedMode is the display mode a VM was last started with.
func (m *Manager) SavedMode(name string) (string, bool) {
	return m.Store.Mode(name)
}

// Unlock clears a stale disk lock. It refuses a running VM. Returns false
// when there was no lock to clear.
func (m *Manager) Unlock(name string) (bool, error) {
	if s, err := m.State(name); err == nil && s == "running" {
		return false, fmt.Errorf("%s is running: stop it first", name)
	}
	return m.releaseDiskLock(name), nil
}

// HostUsage is a running VM's cost to the host: its Virtualization service's
// CPU percentage and resident memory.
func (m *Manager) HostUsage(name string) (float64, uint64, bool) {
	pid, ok := m.vzPID(name)
	if !ok {
		return 0, 0, false
	}
	cpu, rss, err := m.Host.Usage(pid)
	if err != nil {
		return 0, 0, false
	}
	return cpu, rss, true
}

// RunAlive reports whether a "tart run" process for this VM is still alive.
func (m *Manager) RunAlive(name string) bool {
	return m.runAlive(name)
}
