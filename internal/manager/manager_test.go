package manager_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tartui/internal/fake"
	"tartui/internal/manager"
)

type harness struct {
	env  *fake.Env
	mgr  *manager.Manager
	said *[]string
}

func setup(t *testing.T) harness {
	t.Helper()
	home := t.TempDir()
	env := fake.New(home)
	mgr := env.Manager(filepath.Join(home, "cfg"), filepath.Join(home, "logs"))
	said := &[]string{}
	mgr.Say = func(s string) { *said = append(*said, s) }
	return harness{env: env, mgr: mgr, said: said}
}

func (h harness) saidContains(t *testing.T, want string) {
	t.Helper()
	for _, s := range *h.said {
		if strings.Contains(s, want) {
			return
		}
	}
	t.Errorf("no message containing %q; got %q", want, *h.said)
}

func (h harness) state(t *testing.T, name string) string {
	t.Helper()
	s, err := h.mgr.State(name)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (h harness) callsWith(prefix string) int {
	n := 0
	for _, c := range h.env.Calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func TestStartBootsHeadlessBridged(t *testing.T) {
	h := setup(t)
	h.env.AddVM(fake.VM{Name: "base", State: "stopped", CPUs: 2, MemBytes: 4 << 30})

	if err := h.mgr.Start("base", "headless"); err != nil {
		t.Fatal(err)
	}
	if got := h.state(t, "base"); got != "running" {
		t.Fatalf("state = %s, want running", got)
	}
	if h.callsWith("run --no-graphics --net-bridged=en0 base") != 1 {
		t.Errorf("tart run not called with headless+bridged args: %q", h.env.Calls)
	}
	if mode, ok := h.mgr.SavedMode("base"); !ok || mode != "headless" {
		t.Errorf("saved mode = %q, %v; want headless", mode, ok)
	}
}

func TestStartWindowWithoutBridgeUsesNAT(t *testing.T) {
	h := setup(t)
	h.mgr.NetBridged = ""
	h.env.AddVM(fake.VM{Name: "base", State: "stopped", CPUs: 2, MemBytes: 4 << 30})

	if err := h.mgr.Start("base", "window"); err != nil {
		t.Fatal(err)
	}
	if h.callsWith("run base") != 1 {
		t.Errorf("expected plain 'run base', got %q", h.env.Calls)
	}
}

func TestStartAlreadyRunningIsNotAnError(t *testing.T) {
	h := setup(t)
	h.env.AddVM(fake.VM{Name: "up", State: "running", CPUs: 2, MemBytes: 4 << 30})
	h.env.HoldImage("up")

	if err := h.mgr.Start("up", "headless"); err != nil {
		t.Fatal(err)
	}
	h.saidContains(t, "up is already running.")
	if h.callsWith("run") != 0 {
		t.Errorf("should not have launched tart run: %q", h.env.Calls)
	}
}

func TestStartRecoversFromStaleDiskLock(t *testing.T) {
	h := setup(t)
	// A previous run left its Virtualization service behind, holding the image.
	// Tart's stop keeps that service, so only the TERM in releaseDiskLock frees it.
	h.env.AddVM(fake.VM{Name: "dev", State: "stopped", CPUs: 2, MemBytes: 4 << 30, LeaveService: true})
	h.env.HoldImage("dev")

	if err := h.mgr.Start("dev", "window"); err != nil {
		t.Fatalf("start: %v (said %q)", err, *h.said)
	}
	if got := h.state(t, "dev"); got != "running" {
		t.Fatalf("state = %s, want running", got)
	}
	h.saidContains(t, "Cleared the stale lock, retrying...")
	if h.callsWith("signal") == 0 {
		t.Errorf("expected the leftover service to be signalled: %q", h.env.Calls)
	}
}

func TestStartReportsReasonAfterTwoFailures(t *testing.T) {
	h := setup(t)
	h.env.AddVM(fake.VM{Name: "bad", State: "stopped", CPUs: 2, MemBytes: 4 << 30, FailStarts: 2})

	err := h.mgr.Start("bad", "headless")
	if err == nil {
		t.Fatal("expected an error")
	}
	h.saidContains(t, "did not start. Retrying once...")
	h.saidContains(t, "bad did not reach 'running'.")
	h.saidContains(t, "Reason: Virtualization.framework refused to start the VM")
	if h.callsWith("run") != 2 {
		t.Errorf("want 2 launch attempts, got %q", h.env.Calls)
	}
}

// TestStartSaysStillStartingWhileTartRunIsUp pins the "still starting" branch:
// a boot that is slow, not dead, leaves tart run up past the timeout. Start
// reports it and does not launch a second tart run.
func TestStartSaysStillStartingWhileTartRunIsUp(t *testing.T) {
	h := setup(t)
	h.env.AddVM(fake.VM{Name: "slow", State: "stopped", CPUs: 2, MemBytes: 4 << 30, BootStalls: true})

	err := h.mgr.Start("slow", "headless")
	if err == nil || !strings.Contains(err.Error(), "still starting") {
		t.Fatalf("err = %v, want a still-starting error", err)
	}
	h.saidContains(t, "slow has not reached 'running' yet, but its tart process is still up.")
	h.saidContains(t, "It may still be booting")
	if h.callsWith("run") != 1 {
		t.Errorf("want one tart run, got %q", h.env.Calls)
	}
	if h.state(t, "slow") == "running" {
		t.Error("the stalled VM should not be running")
	}
	if !h.mgr.RunAlive("slow") {
		t.Error("the tart run process should still be up")
	}
}

func TestStartRotatesPreviousLog(t *testing.T) {
	h := setup(t)
	h.env.AddVM(fake.VM{Name: "v", State: "stopped", CPUs: 2, MemBytes: 4 << 30})
	logPath := filepath.Join(h.mgr.LogDir, "v.log")
	if err := os.MkdirAll(h.mgr.LogDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logPath, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := h.mgr.Start("v", "headless"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(logPath + ".1"); err != nil {
		t.Errorf("previous log not rotated: %v", err)
	}
}

func TestApplyProfileOnlyWhenDifferent(t *testing.T) {
	h := setup(t)
	vm := h.env.AddVM(fake.VM{Name: "v", State: "stopped", CPUs: 2, MemBytes: 4 << 30})

	if err := h.mgr.ApplyProfile("v", "medium"); err != nil {
		t.Fatal(err)
	}
	if vm.CPUs != 4 || vm.MemBytes != 6<<30 {
		t.Fatalf("after medium: cpus=%d mem=%d", vm.CPUs, vm.MemBytes)
	}
	if last, ok := h.mgr.Store.LastProfile("v"); !ok || last != "medium" {
		t.Errorf("last profile = %q, %v", last, ok)
	}
	before := h.callsWith("set")
	if err := h.mgr.ApplyProfile("v", "medium"); err != nil {
		t.Fatal(err)
	}
	if h.callsWith("set") != before {
		t.Errorf("tart set called again for an unchanged profile")
	}
	if err := h.mgr.ApplyProfile("v", "nope"); err == nil {
		t.Error("unknown profile should fail")
	}
}

func TestStopUsesGraceTimeoutWhileRunning(t *testing.T) {
	h := setup(t)
	h.env.AddVM(fake.VM{Name: "r", State: "running", CPUs: 2, MemBytes: 4 << 30})
	if err := h.mgr.Stop("r", "running"); err != nil {
		t.Fatal(err)
	}
	if h.state(t, "r") != "stopped" {
		t.Fatal("VM should be stopped")
	}
	if h.callsWith("stop --timeout 60 r") != 1 {
		t.Errorf("want timeout 60: %q", h.env.Calls)
	}
}

func TestStopUsesShortTimeoutWhenNotRunning(t *testing.T) {
	h := setup(t)
	h.env.AddVM(fake.VM{Name: "p", State: "paused", CPUs: 2, MemBytes: 4 << 30})
	if err := h.mgr.Stop("p", "suspended"); err != nil {
		t.Fatal(err)
	}
	if h.state(t, "p") != "stopped" {
		t.Fatal("VM should be stopped")
	}
	if h.callsWith("stop --timeout 5 p") != 1 {
		t.Errorf("want timeout 5 for a suspended VM: %q", h.env.Calls)
	}
}

func TestStopWarnsWhenDiskLockPersists(t *testing.T) {
	h := setup(t)
	h.env.AddVM(fake.VM{Name: "r", State: "running", CPUs: 2, MemBytes: 4 << 30, LeaveService: true})
	h.env.HoldImage("r") // stand-in for the service left behind by a stop
	if err := h.mgr.Stop("r", "running"); err != nil {
		t.Fatal(err)
	}
	h.saidContains(t, "r still holds its disk lock.")
}

func TestForceKillUsesZeroTimeout(t *testing.T) {
	h := setup(t)
	h.env.AddVM(fake.VM{Name: "r", State: "running", CPUs: 2, MemBytes: 4 << 30})
	if err := h.mgr.ForceKill("r"); err != nil {
		t.Fatal(err)
	}
	if h.callsWith("stop --timeout 0 r") != 1 {
		t.Errorf("want timeout 0: %q", h.env.Calls)
	}
}

func TestSuspendNonMacOSWarnsAndCannotResume(t *testing.T) {
	h := setup(t)
	h.env.AddVM(fake.VM{Name: "lin", State: "running", OS: "linux", CPUs: 2, MemBytes: 4 << 30})

	warns := h.mgr.SuspendWarnings("lin")
	if len(warns) == 0 || !strings.Contains(warns[0], "macOS-only") {
		t.Errorf("expected macOS-only warning, got %q", warns)
	}
	if err := h.mgr.CheckResume("lin"); err == nil || !strings.Contains(err.Error(), "linux guest") {
		t.Errorf("CheckResume should refuse a linux guest, got %v", err)
	}
	if err := h.mgr.Suspend("lin"); err != nil {
		t.Fatal(err)
	}
	if got := h.state(t, "lin"); got != "suspended" {
		t.Errorf("state = %s, want suspended (paused normalised)", got)
	}
}

func TestSuspendMacOSHasNoWarnings(t *testing.T) {
	h := setup(t)
	h.env.AddVM(fake.VM{Name: "mac", State: "running", CPUs: 2, MemBytes: 4 << 30})
	if w := h.mgr.SuspendWarnings("mac"); len(w) != 0 {
		t.Errorf("unexpected warnings: %q", w)
	}
}

func TestUnsuspendReusesSavedMode(t *testing.T) {
	h := setup(t)
	h.env.AddVM(fake.VM{Name: "mac", State: "paused", CPUs: 2, MemBytes: 4 << 30})
	if err := h.mgr.Store.SetMode("mac", "window"); err != nil {
		t.Fatal(err)
	}
	if err := h.mgr.CheckResume("mac"); err != nil {
		t.Fatal(err)
	}
	mode, ok := h.mgr.SavedMode("mac")
	if !ok || mode != "window" {
		t.Fatalf("saved mode = %q, %v", mode, ok)
	}
	if err := h.mgr.Start("mac", mode); err != nil {
		t.Fatal(err)
	}
	if h.callsWith("run --net-bridged=en0 mac") != 1 {
		t.Errorf("window start should not pass --no-graphics: %q", h.env.Calls)
	}
}

func TestBudgetWarnsWhenHostWouldBeOvercommitted(t *testing.T) {
	h := setup(t) // 8 CPUs, 16 GiB host
	h.env.AddVM(fake.VM{Name: "run", State: "running", CPUs: 4, MemBytes: 4 << 30})

	under, err := h.mgr.CheckBudget("new", 2, 2<<30)
	if err != nil || under.Over {
		t.Errorf("2 more vCPUs should fit: over=%v err=%v", under.Over, err)
	}
	over, err := h.mgr.CheckBudget("new", 4, 2<<30)
	if err != nil || !over.Over {
		t.Errorf("4 more vCPUs should be over budget: over=%v err=%v", over.Over, err)
	}
	if !strings.Contains(over.Message(), "would get 8 of 8 CPUs") {
		t.Errorf("message = %q", over.Message())
	}
}

func TestUnlockRefusesRunningVM(t *testing.T) {
	h := setup(t)
	h.env.AddVM(fake.VM{Name: "r", State: "running", CPUs: 2, MemBytes: 4 << 30})
	if _, err := h.mgr.Unlock("r"); err == nil || !strings.Contains(err.Error(), "stop it first") {
		t.Errorf("want refusal, got %v", err)
	}
}

func TestUnlockClearsStaleLockOnce(t *testing.T) {
	h := setup(t)
	h.env.AddVM(fake.VM{Name: "s", State: "stopped", CPUs: 2, MemBytes: 4 << 30})
	h.env.HoldImage("s")

	released, err := h.mgr.Unlock("s")
	if err != nil || !released {
		t.Fatalf("first unlock: released=%v err=%v", released, err)
	}
	released, err = h.mgr.Unlock("s")
	if err != nil || released {
		t.Errorf("second unlock should find nothing: released=%v err=%v", released, err)
	}
}

func TestDiskSummaryAndHostUsage(t *testing.T) {
	h := setup(t)
	h.env.AddVM(fake.VM{Name: "r", State: "running", CPUs: 2, MemBytes: 4 << 30})
	h.env.HoldImage("r")
	if got := h.mgr.DiskSummary("r"); !strings.HasPrefix(got, "in use by:") || !strings.Contains(got, "(vz)") {
		t.Errorf("disk summary = %q", got)
	}
	if _, _, ok := h.mgr.HostUsage("r"); !ok {
		t.Error("running VM should report host usage")
	}
	h.env.AddVM(fake.VM{Name: "free", State: "stopped", CPUs: 2, MemBytes: 4 << 30})
	if got := h.mgr.DiskSummary("free"); got != "free" {
		t.Errorf("disk summary = %q, want free", got)
	}
}

func TestFormatBytes(t *testing.T) {
	cases := map[uint64]string{
		4 << 30:   "4 GiB",
		3 << 29:   "1.5 GiB",
		512 << 20: "512 MiB",
		0:         "0 GiB",
	}
	for in, want := range cases {
		if got := manager.FormatBytes(in); got != want {
			t.Errorf("FormatBytes(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestDefaultProfileFollowsCurrentSize(t *testing.T) {
	h := setup(t)
	profiles, _ := h.mgr.Profiles()

	h.env.AddVM(fake.VM{Name: "match", State: "stopped", CPUs: 4, MemBytes: 6 << 30})
	if name, why := h.mgr.DefaultProfile("match", profiles); name != "medium" || why != "current size" {
		t.Errorf("matching VM: got %q (%s), want medium (current size)", name, why)
	}

	h.env.AddVM(fake.VM{Name: "odd", State: "stopped", CPUs: 3, MemBytes: 5 << 30})
	if name, why := h.mgr.DefaultProfile("odd", profiles); name != "small" || why != "default" {
		t.Errorf("unmatched VM: got %q (%s), want small (default)", name, why)
	}

	if err := h.mgr.Store.SetLastProfile("match", "xlarge"); err != nil {
		t.Fatal(err)
	}
	if name, why := h.mgr.DefaultProfile("match", profiles); name != "xlarge" || why != "last used" {
		t.Errorf("last used should win: got %q (%s)", name, why)
	}
}

// TestBudgetNeverOverWhenHostTotalsUnknown pins F8: with the host's CPU or
// memory total unknown (0), the budget is not checked, so no boot is flagged.
func TestBudgetNeverOverWhenHostTotalsUnknown(t *testing.T) {
	h := setup(t)
	h.env.AddVM(fake.VM{Name: "run", State: "running", CPUs: 4, MemBytes: 4 << 30})

	for _, tc := range []struct{ cpus, mem uint64 }{{0, 0}, {8, 0}, {0, 16 << 30}} {
		h.env.CPUCount = int(tc.cpus)
		h.env.Mem = tc.mem
		b, err := h.mgr.CheckBudget("new", 6, 12<<30)
		if err != nil {
			t.Fatal(err)
		}
		if b.Over {
			t.Errorf("host %d CPUs, %d bytes: over budget with an unknown total", tc.cpus, tc.mem)
		}
	}

	h.env.CPUCount, h.env.Mem = 0, 0
	b, _ := h.mgr.CheckBudget("new", 6, 12<<30)
	if !strings.Contains(b.Message(), "would get 10 of unknown CPUs and 16 GiB of unknown memory") {
		t.Errorf("message = %q, want 'unknown' for the host totals", b.Message())
	}
}
