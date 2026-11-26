package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tartui/internal/fake"
	"tartui/internal/tart"
)

// TestEmptyEnvironmentIsUnset pins F11: an empty TART, TART_HOME or
// TART_MANAGER_* variable means the default, as in tart-manager.
func TestEmptyEnvironmentIsUnset(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "tart"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	t.Setenv("PATH", bin)
	t.Setenv("HOME", home)
	t.Setenv("TART", "")
	t.Setenv("TART_HOME", "")
	t.Setenv("TART_MANAGER_SHUTDOWN_TIMEOUT", "")
	t.Setenv("TART_MANAGER_START_TIMEOUT", "")
	t.Setenv("TART_MANAGER_START_GRACE", "")

	mgr, err := buildManager()
	if err != nil {
		t.Fatal(err)
	}
	client := mgr.Tart.(*tart.Client)
	if client.Bin != "tart" {
		t.Errorf("Bin = %q, want tart", client.Bin)
	}
	if want := filepath.Join(home, ".tart"); client.Home != want {
		t.Errorf("Home = %q, want %q", client.Home, want)
	}
	if mgr.ShutdownTimeout != 60 || mgr.StartTimeout != 45 || mgr.StartGrace != 10 {
		t.Errorf("timeouts = %d/%d/%d, want 60/45/10", mgr.ShutdownTimeout, mgr.StartTimeout, mgr.StartGrace)
	}
}

// TestNetworkVariablesStillRejectEmpty pins the unchanged network settings:
// an empty TART_NET_MODE or TART_NET_BRIDGED is still an error.
func TestNetworkVariablesStillRejectEmpty(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "tart"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("HOME", t.TempDir())

	t.Setenv("TART_NET_MODE", "")
	if _, err := buildManager(); err == nil {
		t.Error("empty TART_NET_MODE should be an error")
	}
	t.Setenv("TART_NET_MODE", "bridged")
	t.Setenv("TART_NET_BRIDGED", "")
	if _, err := buildManager(); err == nil {
		t.Error("empty TART_NET_BRIDGED should be an error")
	}
}

// TestHostOverridesAreValidated checks that a bad TARTUI_HOST_* value is
// reported, not silently ignored.
func TestHostOverridesAreValidated(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "tart"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TARTUI_HOST_CPUS", "ten")
	if _, err := buildManager(); err == nil || !strings.Contains(err.Error(), "TARTUI_HOST_CPUS") {
		t.Errorf("bad TARTUI_HOST_CPUS: err = %v", err)
	}
}

// TestResourcesSaysUnknownForUnreadHostTotals pins F8 for `resources`.
func TestResourcesSaysUnknownForUnreadHostTotals(t *testing.T) {
	home := t.TempDir()
	env := fake.New(home)
	env.CPUCount = 0
	env.Mem = 0
	env.AddVM(fake.VM{Name: "a", State: "stopped", CPUs: 2, MemBytes: 4 << 30})
	mgr := env.Manager(filepath.Join(home, "cfg"), filepath.Join(home, "logs"))

	var out bytes.Buffer
	if err := resources(mgr, &out); err != nil {
		t.Fatal(err)
	}
	want := "of unknown host CPUs and 0 GiB of unknown memory."
	if !strings.Contains(out.String(), want) {
		t.Errorf("resources output:\n%s\nwant it to contain %q", out.String(), want)
	}
}
