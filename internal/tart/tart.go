// Package tart wraps the tart CLI and reads VM config files.
package tart

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
)

// VM is one local Tart VM. CPUs and MemBytes are zero when the VM's
// config.json cannot be read.
type VM struct {
	Name     string
	State    string
	CPUs     int
	MemBytes uint64
}

// RunOptions controls how a VM is booted.
type RunOptions struct {
	Headless     bool
	BridgedIface string // empty: Tart's default NAT networking
}

// Client runs the tart binary. Bin and Home default to "tart" and ~/.tart.
type Client struct {
	Bin  string
	Home string
}

// VMDir is where Tart keeps a VM's files (config.json, disk images).
func (c *Client) VMDir(name string) string {
	return filepath.Join(c.Home, "vms", name)
}

func (c *Client) run(args ...string) ([]byte, error) {
	cmd := exec.Command(c.Bin, args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		return out.Bytes(), fmt.Errorf("tart %v: %w: %s", args, err, bytes.TrimSpace(out.Bytes()))
	}
	return out.Bytes(), nil
}

// List returns every local VM. Resources come from each VM's config.json,
// which is read directly: it never attaches a disk image.
func (c *Client) List() ([]VM, error) {
	out, err := c.run("list", "--format", "json", "--source", "local")
	if err != nil {
		return nil, err
	}
	return c.parseList(out)
}

func (c *Client) parseList(data []byte) ([]VM, error) {
	var entries []struct {
		Name  string `json:"Name"`
		State string `json:"State"`
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, fmt.Errorf("could not parse tart list: %w", err)
	}
	var vms []VM
	for _, e := range entries {
		if e.Name == "" || e.State == "" {
			continue
		}
		vm := VM{Name: e.Name, State: e.State}
		if cpus, mem, ok := c.Resources(e.Name); ok {
			vm.CPUs, vm.MemBytes = cpus, mem
		}
		vms = append(vms, vm)
	}
	return vms, nil
}

// Resources returns a VM's configured vCPUs and memory in bytes.
func (c *Client) Resources(name string) (int, uint64, bool) {
	data, err := os.ReadFile(filepath.Join(c.VMDir(name), "config.json"))
	if err != nil {
		return 0, 0, false
	}
	var cfg struct {
		CPUCount   *int    `json:"cpuCount"`
		MemorySize *uint64 `json:"memorySize"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil || cfg.CPUCount == nil || cfg.MemorySize == nil {
		return 0, 0, false
	}
	return *cfg.CPUCount, *cfg.MemorySize, true
}

// GuestOS returns "darwin" or "linux" for a VM.
func (c *Client) GuestOS(name string) (string, error) {
	out, err := c.run("get", name, "--format", "json")
	if err != nil {
		return "", err
	}
	var v struct {
		OS string `json:"OS"`
	}
	if err := json.Unmarshal(out, &v); err != nil || v.OS == "" {
		return "", fmt.Errorf("could not read guest OS of %s", name)
	}
	return v.OS, nil
}

// Run starts a VM detached from this process, in its own session, with its
// output appended to logPath. The VM keeps running when the TUI exits.
func (c *Client) Run(name string, opts RunOptions, logPath string) error {
	args := []string{"run"}
	if opts.Headless {
		args = append(args, "--no-graphics")
	}
	if opts.BridgedIface != "" {
		args = append(args, "--net-bridged="+opts.BridgedIface)
	}
	args = append(args, name)

	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return err
	}
	log, err := os.OpenFile(logPath, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer log.Close()

	cmd := exec.Command(c.Bin, args...)
	cmd.Dir = "/"
	cmd.Stdout = log
	cmd.Stderr = log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	// The child outlives tartui, but it must still be reaped when it exits:
	// an unwaited child stays a zombie until this process ends.
	go cmd.Wait()
	return nil
}

// Set changes a stopped VM's vCPUs and memory (memory in MiB, as tart expects).
func (c *Client) Set(name string, cpus int, memMiB uint64) error {
	_, err := c.run("set", name, "--cpu", strconv.Itoa(cpus), "--memory", strconv.FormatUint(memMiB, 10))
	return err
}

// Stop shuts a VM down. A timeout of 0 kills it at once.
func (c *Client) Stop(name string, timeoutSec int) error {
	_, err := c.run("stop", "--timeout", strconv.Itoa(timeoutSec), name)
	return err
}

// Suspend snapshots a running VM.
func (c *Client) Suspend(name string) error {
	_, err := c.run("suspend", name)
	return err
}
