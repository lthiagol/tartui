// tartui: a terminal UI for local Tart VMs. Same features as tart-manager.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"

	tea "charm.land/bubbletea/v2"

	"tartui/internal/config"
	"tartui/internal/host"
	"tartui/internal/manager"
	"tartui/internal/tart"
	"tartui/internal/ui"
)

const usage = `tartui — interactive Tart VM control

Usage:
  tartui                       open the picker
  tartui help                  show this help
  tartui doctor                report VM state and disk-lock state
  tartui unlock <vm>           clear a stale disk lock left by a dead VM
  tartui resources             configured vCPU/memory per VM, and live host
                               CPU/memory of the running ones
  tartui --status <vm>         print a VM's state (exit 1 if unknown)
  tartui --vm-alive <vm>       exit 0 when a "tart run" process for the VM is alive

Environment:
  TART_MANAGER_SHUTDOWN_TIMEOUT  seconds tart stop waits before killing (default 60)
  TART_MANAGER_START_TIMEOUT     seconds a start may take before it is
                                 considered failed (default 45)
  TART_MANAGER_START_GRACE       seconds a starting VM is left alone before
                                 its state is queried (default 10)
  TART_NET_BRIDGED               bridge interface passed to tart run (default en0)
  TART_NET_MODE                  bridged (default) or shared for Tart's NAT
  TART                           tart binary (default: tart on PATH)
  TART_HOME                      Tart's home directory (default ~/.tart)

Requires: tart. Start and Restart ask for a resource profile, then a window or
headless. Tart cannot change either on a running VM; they apply on the next boot.

Profiles: ~/.config/tartui/profiles, one per line: name vcpu memory_gib
  (for example: medium 4 6). Blank lines and # comments are skipped.
  Built in when the file is missing or has no valid line: small 2 4,
  medium 4 6, large 6 6, xlarge 6 8.
Settings: ~/.config/tartui.
Logs: ~/Library/Logs/tartui/<name>.log
`

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		// A non-zero status from a subcommand is its whole answer: no message.
		var status exitError
		if errors.As(err, &status) {
			os.Exit(int(status))
		}
		fmt.Fprintln(os.Stderr, "tartui:", err)
		os.Exit(1)
	}
}

// exitError carries a non-zero exit status that is not an error message.
type exitError int

func (e exitError) Error() string { return "exit " + strconv.Itoa(int(e)) }

func run(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return runTUI()
	}
	switch args[0] {
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return nil
	}

	mgr, err := buildManager()
	if err != nil {
		return err
	}
	switch args[0] {
	case "doctor":
		return doctor(mgr, stdout)
	case "resources":
		return resources(mgr, stdout)
	case "unlock":
		if len(args) < 2 {
			return errors.New("usage: tartui unlock <vm>")
		}
		return unlock(mgr, args[1], stdout)
	case "--status":
		if len(args) < 2 {
			return errors.New("usage: tartui --status <vm>")
		}
		st, err := mgr.State(args[1])
		if err != nil {
			return exitError(1)
		}
		fmt.Fprintln(stdout, st)
		return nil
	case "--vm-alive":
		if len(args) < 2 {
			return errors.New("usage: tartui --vm-alive <vm>")
		}
		if mgr.RunAlive(args[1]) {
			return nil
		}
		return exitError(1)
	}
	return fmt.Errorf("unknown argument: %s (see 'tartui help')", args[0])
}

func runTUI() error {
	mgr, err := buildManager()
	if err != nil {
		return err
	}
	_, err = tea.NewProgram(ui.New(mgr)).Run()
	return err
}

// buildManager reads the environment and wires the real Tart and host.
func buildManager() (*manager.Manager, error) {
	bin := envOr("TART", "tart")
	if _, err := exec.LookPath(bin); err != nil {
		return nil, errors.New("tart not found (brew install cirruslabs/cli/tart)")
	}

	shutdown, err := envInt("TART_MANAGER_SHUTDOWN_TIMEOUT", 60, 1)
	if err != nil {
		return nil, err
	}
	start, err := envInt("TART_MANAGER_START_TIMEOUT", 45, 1)
	if err != nil {
		return nil, err
	}
	grace, err := envInt("TART_MANAGER_START_GRACE", 10, 0)
	if err != nil {
		return nil, err
	}
	// host.System reads these; checked here so a typo is reported.
	for _, key := range []string{"TARTUI_HOST_CPUS", "TARTUI_HOST_MEM_GIB"} {
		if _, err := envInt(key, 0, 1); err != nil {
			return nil, err
		}
	}

	// Unlike the variables above, an empty network variable is an error.
	netMode, ok := os.LookupEnv("TART_NET_MODE")
	if !ok {
		netMode = "bridged"
	}
	if netMode != "bridged" && netMode != "shared" {
		return nil, errors.New("TART_NET_MODE must be 'bridged' or 'shared'")
	}
	netBridged := ""
	if netMode == "bridged" {
		netBridged, ok = os.LookupEnv("TART_NET_BRIDGED")
		if !ok {
			netBridged = "en0"
		}
		if netBridged == "" {
			return nil, errors.New("TART_NET_BRIDGED must not be empty (use TART_NET_MODE=shared for NAT)")
		}
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	configDir, err := config.DefaultDir()
	if err != nil {
		return nil, err
	}

	client := &tart.Client{Bin: bin, Home: envOr("TART_HOME", home+"/.tart")}
	mgr := &manager.Manager{
		Tart:            client,
		Host:            host.System{},
		Store:           config.Store{Dir: configDir},
		Clock:           manager.RealClock{},
		LogDir:          home + "/Library/Logs/tartui",
		NetBridged:      netBridged,
		ShutdownTimeout: shutdown,
		StartTimeout:    start,
		StartGrace:      grace,
	}
	return mgr, nil
}

// envOr returns the variable's value, or def when it is unset or empty.
func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// envInt returns the variable as an integer, or def when it is unset or empty.
func envInt(key string, def, min int) (int, error) {
	v := os.Getenv(key)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < min {
		if min == 0 {
			return 0, fmt.Errorf("%s must be a non-negative integer", key)
		}
		return 0, fmt.Errorf("%s must be a positive integer", key)
	}
	return n, nil
}

func doctor(mgr *manager.Manager, out io.Writer) error {
	vms, err := mgr.List()
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "%-18s %-10s %s\n", "VM", "state", "disk")
	for _, v := range vms {
		fmt.Fprintf(out, "%-18s %-10s %s\n", v.Name, v.State, mgr.DiskSummary(v.Name))
	}
	fmt.Fprintln(out)
	fmt.Fprintln(out, "Virtualization services running:")
	for _, p := range mgr.VZServices() {
		cmd := p.Command
		if len(cmd) > 100 {
			cmd = cmd[:100]
		}
		fmt.Fprintf(out, "  pid %d: %s\n", p.PID, cmd)
	}
	return nil
}

func resources(mgr *manager.Manager, out io.Writer) error {
	vms, err := mgr.List()
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "%-18s %-10s %-8s %5s %9s %9s %9s\n", "VM", "state", "profile", "vCPU", "memory", "host CPU", "host mem")
	var allocCPU int
	var allocMem uint64
	for _, v := range vms {
		profile := "-"
		if p, ok := mgr.Store.LastProfile(v.Name); ok {
			profile = p
		}
		cpu, mem, hcpu, hmem := "?", "?", "-", "-"
		if v.CPUs > 0 {
			cpu = strconv.Itoa(v.CPUs)
			mem = manager.FormatBytes(v.MemBytes)
			if v.State == "running" {
				allocCPU += v.CPUs
				allocMem += v.MemBytes
			}
		}
		if v.State == "running" {
			if c, rss, ok := mgr.HostUsage(v.Name); ok {
				hcpu = fmt.Sprintf("%.1f%%", c)
				hmem = manager.FormatBytes(rss)
			} else {
				hcpu, hmem = "?", "?"
			}
		}
		fmt.Fprintf(out, "%-18s %-10s %-8s %5s %9s %9s %9s\n", v.Name, v.State, profile, cpu, mem, hcpu, hmem)
	}
	fmt.Fprintln(out)
	fmt.Fprintf(out, "Running VMs are given %d of %s host CPUs and %s of %s memory.\n",
		allocCPU, manager.CPUTotal(mgr.Host.CPUs()), manager.FormatBytes(allocMem), manager.MemTotal(mgr.Host.MemBytes()))
	return nil
}

func unlock(mgr *manager.Manager, name string, out io.Writer) error {
	released, err := mgr.Unlock(name)
	if err != nil {
		return err
	}
	if !released {
		return fmt.Errorf("nothing to clear for %s (no stale disk lock)", name)
	}
	fmt.Fprintf(out, "tartui: cleared the stale lock on %s\n", name)
	return nil
}
