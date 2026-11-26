package ui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"

	"tartui/internal/fake"
	"tartui/internal/host"
)

// pump runs cmd and feeds its messages to the model one at a time, in the order
// they were given, until stop reports true after a message. It returns the model
// and the commands not yet run. Spinner ticks are skipped: they only animate.
// Unlike drain, it lets a test look at the frame between two messages.
func pump(t *testing.T, m Model, cmd tea.Cmd, stop func(Model) bool) (Model, tea.Cmd) {
	t.Helper()
	pending := []tea.Cmd{cmd}
	for len(pending) > 0 {
		c := pending[0]
		pending = pending[1:]
		if c == nil {
			continue
		}
		switch msg := c().(type) {
		case nil:
		case tea.BatchMsg:
			pending = append(append([]tea.Cmd{}, msg...), pending...)
		case spinner.TickMsg:
		default:
			next, c2 := m.Update(msg)
			m = next.(Model)
			pending = append([]tea.Cmd{c2}, pending...)
			if stop(m) {
				return m, tea.Batch(pending...)
			}
		}
	}
	return m, nil
}

func never(Model) bool { return false }

// countingHost counts the calls made to the host through it.
type countingHost struct {
	host.Host
	calls *int
}

func (h countingHost) FindProcesses(s string) []host.Process {
	*h.calls++
	return h.Host.FindProcesses(s)
}

func (h countingHost) Command(pid int) string {
	*h.calls++
	return h.Host.Command(pid)
}

func (h countingHost) Usage(pid int) (float64, uint64, error) {
	*h.calls++
	return h.Host.Usage(pid)
}

func (h countingHost) Holders(paths []string) []int {
	*h.calls++
	return h.Host.Holders(paths)
}

func (h countingHost) Locked(paths []string) bool {
	*h.calls++
	return h.Host.Locked(paths)
}

func (h countingHost) Signal(pid int, sig syscall.Signal) error {
	*h.calls++
	return h.Host.Signal(pid, sig)
}

func (h countingHost) CPUs() int {
	*h.calls++
	return h.Host.CPUs()
}

func (h countingHost) MemBytes() uint64 {
	*h.calls++
	return h.Host.MemBytes()
}

func TestBusyShowsProgressLinesBeforeTheResult(t *testing.T) {
	env, m := sized(t, 100, 30)
	vm := env.AddVM(fake.VM{Name: "alpha", State: "stopped", CPUs: 2, MemBytes: 4 << 30})
	env.HoldImage("alpha") // a leftover process holds the disk: Start must clear the lock
	m = send(t, m, refreshed{vms: mustList(t, m)})
	m = send(t, m, key("enter")) // open alpha
	m = send(t, m, key("enter")) // Start: the profile prompt
	m = send(t, m, key("enter")) // the default profile
	next, cmd := m.Update(key("enter"))
	m, rest := pump(t, next.(Model), cmd, func(m Model) bool { return len(m.live) > 0 })

	if m.mode != dBusy {
		t.Fatalf("the first progress line should arrive on the busy screen, mode=%v", m.mode)
	}
	if !strings.Contains(flat(m.View().Content), "still locked by a leftover process") {
		t.Errorf("the progress line is not on the busy screen:\n%s", m.View().Content)
	}

	m, _ = pump(t, m, rest, func(m Model) bool { return m.mode == dActions })
	if vm.State != "running" {
		t.Errorf("VM state = %s, want running", vm.State)
	}
	if !strings.Contains(flat(m.View().Content), "Cleared the stale lock") {
		t.Errorf("the result should keep every line as a note:\n%s", m.View().Content)
	}
	if !strings.Contains(flat(m.View().Content), "✓ alpha started") {
		t.Errorf("the result should also show as a toast:\n%s", m.View().Content)
	}
}

func TestStopLeavesTheActionsOfTheStoppedVM(t *testing.T) {
	env, m := sized(t, 100, 26)
	vm := env.AddVM(fake.VM{Name: "alpha", State: "running", CPUs: 2, MemBytes: 4 << 30})
	env.HoldImage("alpha")
	m = send(t, m, refreshed{vms: mustList(t, m)})
	m = send(t, m, key("enter")) // open alpha
	m = send(t, m, key("enter")) // Stop: the confirm

	next, cmd := m.Update(key("enter")) // Yes
	m, rest := pump(t, next.(Model), cmd, func(m Model) bool { return m.mode == dActions })

	if vm.State != "stopped" {
		t.Fatalf("VM state = %s, want stopped", vm.State)
	}
	if rest != nil {
		t.Errorf("the finished stop asked for more work (a second read)")
	}
	if m.cur.State != "stopped" || strings.Join(m.actions, ",") != actStart {
		t.Errorf("actions after stop = %v (state %s), want Start", m.actions, m.cur.State)
	}
}

func TestTickReadsOnlyWhenIdle(t *testing.T) {
	env, m := sized(t, 100, 26)
	env.AddVM(fake.VM{Name: "alpha", State: "running", CPUs: 2, MemBytes: 4 << 30})
	env.HoldImage("alpha")
	m = send(t, m, refreshed{vms: mustList(t, m)})

	next, cmd := m.Update(tickMsg{})
	if cmd == nil {
		t.Errorf("an idle tick should read the VMs")
	}
	m = send(t, next.(Model), refreshed{vms: mustList(t, m)})

	m = send(t, m, key("enter")) // open alpha
	m = send(t, m, key("enter")) // Stop: the confirm
	next, _ = m.Update(key("enter"))
	m = next.(Model) // the stop is running: it is not run here
	if m.mode != dBusy {
		t.Fatalf("expected the stop to be running, mode=%v", m.mode)
	}
	_, cmd = m.Update(tickMsg{})
	if cmd != nil {
		t.Errorf("a tick while busy should start nothing")
	}
}

func TestFirstWindowSizeStartsTheRefreshTimer(t *testing.T) {
	_, m := setup(t)
	m.every = refreshEvery

	next, cmd := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	if cmd == nil {
		t.Fatal("the first window size should arm the refresh timer")
	}
	_, cmd = next.(Model).Update(tea.WindowSizeMsg{Width: 90, Height: 30})
	if cmd != nil {
		t.Errorf("a second window size should not arm a second timer")
	}
}

func TestEscDuringBudgetCheckCancelsTheFlow(t *testing.T) {
	// Two vCPU of three are over the budget, so a late result would open the confirm.
	env, m := setupWith(t, func(env *fake.Env) { env.CPUCount = 3 })
	vm := env.AddVM(fake.VM{Name: "alpha", State: "stopped", CPUs: 2, MemBytes: 4 << 30})
	m = send(t, m, refreshed{vms: mustList(t, m)})
	m = send(t, m, key("enter")) // open alpha
	m = send(t, m, key("enter")) // Start
	m = send(t, m, key("enter")) // the default profile

	next, cmd := m.Update(key("enter")) // headless: the budget check starts
	m = next.(Model)
	if m.mode != dBusy || !strings.Contains(flat(m.View().Content), "Checking") {
		t.Fatalf("the budget check should show Checking, mode=%v:\n%s", m.mode, m.View().Content)
	}

	next, _ = m.Update(key("down")) // keys other than esc are ignored
	m = next.(Model)
	if m.mode != dBusy {
		t.Errorf("a key other than esc changed the mode to %v during the check", m.mode)
	}

	next, _ = m.Update(key("esc"))
	m = next.(Model)
	if m.mode != dActions {
		t.Fatalf("esc should cancel the check, mode=%v", m.mode)
	}

	m, _ = pump(t, m, cmd, never) // the late result arrives
	if m.mode != dActions {
		t.Errorf("the late check result changed the mode to %v", m.mode)
	}
	if vm.State != "stopped" {
		t.Errorf("the cancelled start changed the VM to %s", vm.State)
	}
}

func TestManagerCallsWaitForTheOneInFlight(t *testing.T) {
	env, m := setup(t)
	env.AddVM(fake.VM{Name: "alpha", State: "stopped", CPUs: 2, MemBytes: 4 << 30})
	m = send(t, m, refreshed{vms: mustList(t, m)})

	next, read := m.Update(key("r")) // a read of the VMs, in flight but not run yet
	m = next.(Model)
	if read == nil {
		t.Fatal("r should read the VMs")
	}

	next, cmd := m.Update(key("enter")) // open alpha: its read would be a second one
	m = next.(Model)
	if cmd != nil {
		t.Errorf("a read while one is in flight should not start")
	}

	next, cmd = m.Update(key("enter")) // Start: its check waits for the read
	m = next.(Model)
	if cmd != nil || m.mode != dBusy {
		t.Fatalf("Start should wait behind the read: cmd set=%v mode=%v", cmd != nil, m.mode)
	}

	next, cmd = m.Update(read()) // the read's result starts the waiting check
	m = next.(Model)
	if cmd == nil {
		t.Fatal("the waiting check should start when the read returns")
	}
	m, _ = pump(t, m, cmd, func(m Model) bool { return m.mode == dPrompt })
	if m.ch.step != "Profile" {
		t.Errorf("expected the profile prompt after the check, step=%q", m.ch.step)
	}
}

func TestHostUsageOfARunningVMAppearsAfterATick(t *testing.T) {
	env, m := sized(t, 100, 26)
	env.AddVM(fake.VM{Name: "alpha", State: "running", CPUs: 2, MemBytes: 4 << 30})
	env.HoldImage("alpha")
	m = send(t, m, refreshed{vms: mustList(t, m)})

	// Open the VM and deliver its read without usage: the menu has none yet.
	next, _ := m.Update(key("enter"))
	m = next.(Model)
	m = send(t, m, refreshed{vms: mustList(t, m)})
	if strings.Contains(m.View().Content, "12.5%") {
		t.Fatalf("no usage was read yet, but the detail shows it:\n%s", m.View().Content)
	}

	m = send(t, m, tickMsg{})
	view := m.View().Content
	if !strings.Contains(view, "12.5%") || !strings.Contains(view, "2.0 GiB") {
		t.Errorf("the tick should bring the host usage to the detail:\n%s", view)
	}
}

func TestDrawingAndKeysNeverAskTheHost(t *testing.T) {
	home := t.TempDir()
	env := fake.New(home)
	env.AddVM(fake.VM{Name: "alpha", State: "running", CPUs: 2, MemBytes: 4 << 30})
	env.HoldImage("alpha")
	mgr := env.Manager(filepath.Join(home, "cfg"), filepath.Join(home, "logs"))
	calls := 0
	mgr.Host = countingHost{Host: mgr.Host, calls: &calls}
	m := New(mgr)
	m.every = 0
	m = drain(t, m, m.Init())
	m = send(t, m, tea.WindowSizeMsg{Width: 100, Height: 26})
	m = send(t, m, refreshed{vms: mustList(t, m)})
	calls = 0

	for _, k := range []string{"enter", "down", "esc", "enter", "r"} {
		_ = m.View()
		next, _ := m.Update(key(k))
		m = next.(Model)
	}
	_ = m.View()
	if calls != 0 {
		t.Errorf("drawing and keys asked the host %d times", calls)
	}
}

func TestRemovedVMLeavesANoteOnTheList(t *testing.T) {
	env, m := sized(t, 60, 20)
	env.AddVM(fake.VM{Name: "alpha", State: "stopped", CPUs: 2, MemBytes: 4 << 30})
	m = send(t, m, refreshed{vms: mustList(t, m)})
	m = send(t, m, key("enter")) // open alpha

	delete(env.VMs, "alpha")
	m = send(t, m, tickMsg{})

	if m.focus != focusList {
		t.Fatalf("a removed VM should return to the list, focus=%v", m.focus)
	}
	if !strings.Contains(flat(m.View().Content), "alpha was removed.") {
		t.Errorf("the list should say alpha was removed:\n%s", m.View().Content)
	}
}

func TestListErrorShowsOnEveryScreen(t *testing.T) {
	env, m := sized(t, 100, 30)
	env.AddVM(fake.VM{Name: "alpha", State: "stopped", CPUs: 2, MemBytes: 4 << 30})
	m = send(t, m, refreshed{vms: mustList(t, m)})
	m = send(t, m, refreshed{err: errors.New("tart is busy")})

	if !strings.Contains(flat(m.View().Content), "tart is busy") {
		t.Errorf("list screen misses the list error:\n%s", m.View().Content)
	}
	// Opening alpha starts a read; the read fails, as the error says.
	next, _ := m.Update(key("enter"))
	m = send(t, next.(Model), refreshed{err: errors.New("tart is busy")})
	if !strings.Contains(flat(m.View().Content), "tart is busy") {
		t.Errorf("actions screen misses the list error:\n%s", m.View().Content)
	}
	m = send(t, m, key("enter")) // Start: the profile prompt
	if m.mode != dPrompt || !strings.Contains(flat(m.View().Content), "tart is busy") {
		t.Errorf("prompt misses the list error (mode %v):\n%s", m.mode, m.View().Content)
	}
}

func TestProfileWarningsShowOnTheProfilePrompt(t *testing.T) {
	home := t.TempDir()
	cfg := filepath.Join(home, "cfg")
	if err := os.MkdirAll(cfg, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg, "profiles"), []byte("medium four 6\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := fake.New(home)
	env.AddVM(fake.VM{Name: "alpha", State: "stopped", CPUs: 2, MemBytes: 4 << 30})
	m := New(env.Manager(cfg, filepath.Join(home, "logs")))
	m.every = 0
	m = drain(t, m, m.Init())
	m = send(t, m, refreshed{vms: mustList(t, m)})
	m = send(t, m, tea.WindowSizeMsg{Width: 100, Height: 30})

	m = send(t, m, key("enter")) // open alpha
	m = send(t, m, key("enter")) // Start
	if m.mode != dPrompt {
		t.Fatalf("expected the profile prompt, mode=%v", m.mode)
	}
	if !strings.Contains(flat(m.View().Content), "Ignoring profile line 'medium four 6'") {
		t.Errorf("the profile prompt should show the profiles file warning:\n%s", m.View().Content)
	}
}

func TestRefusedResumeNoteShowsOnTheActions(t *testing.T) {
	env, m := sized(t, 100, 30)
	env.AddVM(fake.VM{Name: "lin", State: "paused", OS: "linux", CPUs: 2, MemBytes: 4 << 30})
	m = send(t, m, refreshed{vms: mustList(t, m)})
	m = send(t, m, key("enter")) // open lin
	m = send(t, m, key("enter")) // Unsuspend: refused

	if m.mode != dActions {
		t.Fatalf("a refused resume should stay on the actions, mode=%v", m.mode)
	}
	if !strings.Contains(flat(m.View().Content), "this VM is a linux guest") {
		t.Errorf("the refusal should show on the actions:\n%s", m.View().Content)
	}
}

// TestRemovedVMLeavesALookupQueuedBehindARefreshAlone: Start is pressed while a
// refresh is in flight, so its lookup waits behind the refresh. The refresh finds
// the VM gone. The lookup must not open a prompt on the VM the detail moved to.
func TestRemovedVMLeavesALookupQueuedBehindARefreshAlone(t *testing.T) {
	env, m := sizedWith(t, 100, 30, func(env *fake.Env) {
		env.AddVM(fake.VM{Name: "alpha", State: "stopped", CPUs: 2, MemBytes: 4 << 30})
		env.AddVM(fake.VM{Name: "beta", State: "stopped", CPUs: 2, MemBytes: 4 << 30})
	})
	m = send(t, m, refreshed{vms: mustList(t, m)})

	next, read := m.Update(key("r")) // a read of the VMs, in flight
	m = next.(Model)
	next, _ = m.Update(key("enter")) // alpha's detail
	m = next.(Model)
	next, cmd := m.Update(key("enter")) // Start: its lookup waits behind the read
	m = next.(Model)
	if cmd != nil || m.mode != dBusy {
		t.Fatalf("Start should wait behind the read: cmd set=%v mode=%v", cmd != nil, m.mode)
	}

	delete(env.VMs, "alpha")
	next, cmd = m.Update(read()) // the read finds alpha gone
	m = next.(Model)
	m = drain(t, m, cmd) // the lookup that was waiting runs; its result must be dropped

	if m.focus != focusList || m.mode != dActions {
		t.Fatalf("a removed VM should leave the flow for the list: focus=%v mode=%v step=%q", m.focus, m.mode, m.ch.step)
	}
	if m.ch.step != "" {
		t.Errorf("the queued lookup opened a %q prompt on %s", m.ch.step, m.cur.Name)
	}
	if !strings.Contains(flat(m.View().Content), "alpha was removed.") {
		t.Errorf("the list should say alpha was removed:\n%s", m.View().Content)
	}
}

// TestOpQueuedBehindARefreshReportsUnderItsOwnName: Stop is confirmed while a
// refresh is in flight, so the operation waits behind it. The refresh finds the
// VM gone, and the detail moves to beta. The operation's result is for alpha.
func TestOpQueuedBehindARefreshReportsUnderItsOwnName(t *testing.T) {
	env, m := sizedWith(t, 100, 30, twoVMs)
	m = send(t, m, refreshed{vms: mustList(t, m)})

	next, read := m.Update(key("r")) // a read of the VMs, in flight
	m = next.(Model)
	next, _ = m.Update(key("enter")) // alpha's detail
	m = next.(Model)
	next, _ = m.Update(key("enter")) // Stop: the confirm
	m = next.(Model)
	next, cmd := m.Update(key("enter")) // Yes: the operation waits behind the read
	m = next.(Model)
	if cmd != nil || m.mode != dBusy {
		t.Fatalf("Stop should wait behind the read: cmd set=%v mode=%v", cmd != nil, m.mode)
	}

	delete(env.VMs, "alpha")
	next, cmd = m.Update(read()) // the read finds alpha gone; the operation starts
	m = next.(Model)
	m = drain(t, m, cmd)

	if m.op != nil || m.mode != dActions {
		t.Fatalf("the operation should have ended: op set=%v mode=%v", m.op != nil, m.mode)
	}
	if !strings.Contains(flat(m.View().Content), "alpha was removed.") {
		t.Errorf("the result should be reported for alpha:\n%s", m.View().Content)
	}
	if strings.Contains(flat(m.View().Content), "beta") && strings.Contains(m.toast.text, "beta") {
		t.Errorf("the result was reported under beta: toast=%q", m.toast.text)
	}
}
