package host

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// stubCommand puts an executable named name first on PATH. script is shell
// code run with the arguments in "$*". Every call is appended to the returned
// log file, one line per call.
func stubCommand(t *testing.T, name, script string) string {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "calls.log")
	body := "#!/bin/sh\necho \"$*\" >> \"" + log + "\"\n" + script + "\n"
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return log
}

// clearTotals forgets cached host totals before and after a test, and
// unsets the mock overrides so the developer's shell cannot change results.
func clearTotals(t *testing.T) {
	t.Helper()
	totals = totalsCache{}
	t.Cleanup(func() { totals = totalsCache{} })
	t.Setenv("TARTUI_HOST_CPUS", "")
	t.Setenv("TARTUI_HOST_MEM_GIB", "")
}

// TestCommandAsksForFullWidth pins F1: ps must not cut the command line at
// the 79-column fallback it uses when it has no terminal.
func TestCommandAsksForFullWidth(t *testing.T) {
	stubCommand(t, "ps", `case "$*" in
*-ww*) echo "tart run --no-graphics --net-bridged=en0 some-vm" ;;
*) echo "tart run --no-graphics --net-bridged=en0 some-" ;;
esac`)

	if got := (System{}).Command(42); got != "tart run --no-graphics --net-bridged=en0 some-vm" {
		t.Errorf("Command = %q, want the full line (ps was not given -ww)", got)
	}
}

// TestHostTotalsOverrideSysctl pins F8: the mock overrides win over sysctl.
func TestHostTotalsOverrideSysctl(t *testing.T) {
	clearTotals(t)
	stubCommand(t, "sysctl", `case "$*" in
*hw.ncpu*) echo 8 ;;
*hw.memsize*) echo 17179869184 ;;
esac`)
	t.Setenv("TARTUI_HOST_CPUS", "10")
	t.Setenv("TARTUI_HOST_MEM_GIB", "32")

	if got := (System{}).CPUs(); got != 10 {
		t.Errorf("CPUs = %d, want 10 from TARTUI_HOST_CPUS", got)
	}
	if got := (System{}).MemBytes(); got != 32<<30 {
		t.Errorf("MemBytes = %d, want 32 GiB from TARTUI_HOST_MEM_GIB", got)
	}
}

// TestHostTotalsFallBackToSysctl checks that a missing, zero or non-numeric
// override is ignored.
func TestHostTotalsFallBackToSysctl(t *testing.T) {
	for _, bad := range []string{"", "0", "ten", "-2"} {
		clearTotals(t)
		stubCommand(t, "sysctl", `case "$*" in
*hw.ncpu*) echo 8 ;;
*hw.memsize*) echo 17179869184 ;;
esac`)
		t.Setenv("TARTUI_HOST_CPUS", bad)
		t.Setenv("TARTUI_HOST_MEM_GIB", bad)
		if got := (System{}).CPUs(); got != 8 {
			t.Errorf("override %q: CPUs = %d, want 8 from sysctl", bad, got)
		}
		if got := (System{}).MemBytes(); got != 16<<30 {
			t.Errorf("override %q: MemBytes = %d, want 16 GiB from sysctl", bad, got)
		}
	}
}

// TestHostTotalsReadOnce pins F2: sysctl runs once per total, not on every
// call, because the UI asks for the totals on every frame.
func TestHostTotalsReadOnce(t *testing.T) {
	clearTotals(t)
	log := stubCommand(t, "sysctl", `case "$*" in
*hw.ncpu*) echo 8 ;;
*hw.memsize*) echo 17179869184 ;;
esac`)

	for i := 0; i < 3; i++ {
		if got := (System{}).CPUs(); got != 8 {
			t.Fatalf("CPUs = %d, want 8", got)
		}
		if got := (System{}).MemBytes(); got != 16<<30 {
			t.Fatalf("MemBytes = %d, want 16 GiB", got)
		}
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(data), "\n"); n != 2 {
		t.Errorf("sysctl ran %d times, want 2 (once per total):\n%s", n, data)
	}
}
