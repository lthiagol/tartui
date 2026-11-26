package ui

import (
	"path/filepath"
	"strings"
	"testing"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"tartui/internal/fake"
	"tartui/internal/manager"
)

func key(s string) tea.KeyPressMsg {
	switch s {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	}
	r := []rune(s)[0]
	return tea.KeyPressMsg{Code: r, Text: s}
}

// send feeds a key to the model and runs any command it returns, feeding
// the resulting message back, until no more messages come out.
func send(t *testing.T, m Model, msg tea.Msg) Model {
	t.Helper()
	next, cmd := m.Update(msg)
	m = next.(Model)
	return drain(t, m, cmd)
}

func drain(t *testing.T, m Model, cmd tea.Cmd) Model {
	t.Helper()
	if cmd == nil {
		return m
	}
	switch msg := cmd().(type) {
	case nil:
		return m
	case tea.BatchMsg:
		for _, c := range msg {
			m = drain(t, m, c)
		}
		return m
	case spinner.TickMsg:
		// Ticks only animate the spinner; the busy result is what matters.
		return m
	default:
		next, c := m.Update(msg)
		return drain(t, next.(Model), c)
	}
}

func setup(t *testing.T) (*fake.Env, Model) {
	t.Helper()
	home := t.TempDir()
	env := fake.New(home)
	mgr := env.Manager(filepath.Join(home, "cfg"), filepath.Join(home, "logs"))
	m := New(mgr)
	m = send(t, m, m.Init()())
	return env, m
}

func TestListShowsVMsWithoutQuit(t *testing.T) {
	env, m := setup(t)
	env.AddVM(fake.VM{Name: "alpha", State: "stopped", CPUs: 2, MemBytes: 4 << 30})
	m = send(t, m, refreshed{vms: mustList(t, m)})
	view := m.View().Content
	if !strings.Contains(view, "alpha") || !strings.Contains(view, "4 GiB") || !strings.Contains(view, "0 of 1") || strings.Contains(view, "Quit") {
		t.Errorf("list view missing content:\n%s", view)
	}
}

func TestEnterOpensActionsAndEscGoesBack(t *testing.T) {
	env, m := setup(t)
	env.AddVM(fake.VM{Name: "alpha", State: "running", CPUs: 2, MemBytes: 4 << 30})
	env.HoldImage("alpha")
	m = send(t, m, refreshed{vms: mustList(t, m)})

	m = send(t, m, key("enter"))
	if m.screen != scrActions || m.cur.Name != "alpha" {
		t.Fatalf("screen=%v cur=%q", m.screen, m.cur.Name)
	}
	want := []string{actStop, actRestart, actSuspend, actKill, actBack}
	if strings.Join(m.actions, ",") != strings.Join(want, ",") {
		t.Errorf("running actions = %v", m.actions)
	}

	m = send(t, m, key("esc"))
	if m.screen != scrList {
		t.Errorf("esc should return to the list, screen=%v", m.screen)
	}
}

func TestStopAfterConfirmShutsVMDown(t *testing.T) {
	env, m := setup(t)
	vm := env.AddVM(fake.VM{Name: "alpha", State: "running", CPUs: 2, MemBytes: 4 << 30})
	env.HoldImage("alpha")
	m = send(t, m, refreshed{vms: mustList(t, m)})
	m = send(t, m, key("enter"))

	// Stop is the first action; the confirm prompt defaults to Yes.
	m = send(t, m, key("enter"))
	if m.screen != scrChoose {
		t.Fatalf("expected confirm prompt, screen=%v", m.screen)
	}
	m = send(t, m, key("enter"))

	if vm.State != "stopped" {
		t.Errorf("VM state = %s, want stopped", vm.State)
	}
	if m.screen != scrActions {
		t.Errorf("after the action the actions menu should return, screen=%v", m.screen)
	}
}

func TestCancelledConfirmChangesNothing(t *testing.T) {
	env, m := setup(t)
	vm := env.AddVM(fake.VM{Name: "alpha", State: "running", CPUs: 2, MemBytes: 4 << 30})
	env.HoldImage("alpha")
	m = send(t, m, refreshed{vms: mustList(t, m)})
	m = send(t, m, key("enter"))
	m = send(t, m, key("enter"))
	m = send(t, m, key("down")) // No
	m = send(t, m, key("enter"))

	if vm.State != "running" {
		t.Errorf("cancelled stop still changed state to %s", vm.State)
	}
}

func TestStartFlowAsksProfileThenModeAndBoots(t *testing.T) {
	env, m := setup(t)
	vm := env.AddVM(fake.VM{Name: "beta", State: "stopped", CPUs: 2, MemBytes: 4 << 30})
	m = send(t, m, refreshed{vms: mustList(t, m)})
	m = send(t, m, key("enter")) // open the VM
	m = send(t, m, key("enter")) // Start
	if m.screen != scrChoose || !strings.Contains(m.ch.title, "resources") {
		t.Fatalf("expected profile prompt, screen=%v title=%q", m.screen, m.ch.title)
	}
	// Pick "medium", one row down from the preselected "small".
	m = send(t, m, key("down"))
	m = send(t, m, key("enter"))
	if m.screen != scrChoose || !strings.Contains(m.ch.title, "display") {
		t.Fatalf("expected mode prompt, screen=%v title=%q", m.screen, m.ch.title)
	}
	// Mode prompt: the first option, Headless.
	m = send(t, m, key("enter"))

	if vm.State != "running" {
		t.Fatalf("VM state = %s, want running", vm.State)
	}
	if vm.CPUs != 4 || vm.MemBytes != 6<<30 {
		t.Errorf("profile not applied: cpus=%d mem=%d", vm.CPUs, vm.MemBytes)
	}
}

func TestUnsuspendOnLinuxRefusesWithReason(t *testing.T) {
	env, m := setup(t)
	env.AddVM(fake.VM{Name: "lin", State: "paused", OS: "linux", CPUs: 2, MemBytes: 4 << 30})
	m = send(t, m, refreshed{vms: mustList(t, m)})
	m = send(t, m, key("enter"))
	m = send(t, m, key("enter")) // Unsuspend is first for a suspended VM

	if m.screen != scrActions {
		t.Fatalf("should stay on actions, screen=%v", m.screen)
	}
	if len(m.notes) == 0 || !strings.Contains(strings.Join(m.notes, " "), "linux guest") {
		t.Errorf("expected a refusal note, got %q", m.notes)
	}
}

func TestCtrlCQuits(t *testing.T) {
	_, m := setup(t)
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if cmd == nil {
		t.Fatal("ctrl+c should return a quit command")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Errorf("ctrl+c did not quit")
	}
}

func mustList(t *testing.T, m Model) []manager.VMInfo {
	t.Helper()
	vms, err := m.mgr.List()
	if err != nil {
		t.Fatal(err)
	}
	return vms
}

// sized returns a model with a terminal of the given size and the VMs loaded.
func sized(t *testing.T, w, h int) (*fake.Env, Model) {
	t.Helper()
	env, m := setup(t)
	m = send(t, m, tea.WindowSizeMsg{Width: w, Height: h})
	return env, m
}

// clickOn finds the button with the given key and index on screen and clicks it.
func clickOn(t *testing.T, m Model, key string, index int) Model {
	t.Helper()
	_, regs := m.render()
	for _, r := range regs {
		if r.key == key && r.index == index {
			next, cmd := m.Update(tea.MouseClickMsg(tea.Mouse{X: r.x0, Y: r.y0, Button: tea.MouseLeft}))
			return drain(t, next.(Model), cmd)
		}
	}
	t.Fatalf("no button %q #%d on screen:\n%s", key, index, m.View().Content)
	return m
}

func TestPhoneLayoutFitsTheTerminal(t *testing.T) {
	env, m := sized(t, 50, 40)
	env.AddVM(fake.VM{Name: "alpha", State: "stopped", CPUs: 2, MemBytes: 4 << 30})
	m = send(t, m, refreshed{vms: mustList(t, m)})

	lines := strings.Split(m.View().Content, "\n")
	if len(lines) != 40 {
		t.Fatalf("phone frame is %d lines, want 40", len(lines))
	}
	for i, l := range lines {
		if w := lipgloss.Width(l); w > 50 {
			t.Errorf("line %d is %d cells wide, want <= 50: %q", i, w, l)
		}
	}
}

func TestClickingAVMRowOpensIt(t *testing.T) {
	env, m := sized(t, 50, 40)
	env.AddVM(fake.VM{Name: "alpha", State: "stopped", CPUs: 2, MemBytes: 4 << 30})
	m = send(t, m, refreshed{vms: mustList(t, m)})

	m = clickOn(t, m, "enter", 0)
	if m.screen != scrActions || m.cur.Name != "alpha" {
		t.Fatalf("click should open alpha: screen=%v cur=%q", m.screen, m.cur.Name)
	}
}

func TestClickingYesRunsTheConfirm(t *testing.T) {
	env, m := sized(t, 100, 26)
	vm := env.AddVM(fake.VM{Name: "alpha", State: "running", CPUs: 2, MemBytes: 4 << 30})
	env.HoldImage("alpha")
	m = send(t, m, refreshed{vms: mustList(t, m)})
	m = clickOn(t, m, "enter", 0) // open alpha
	m = clickOn(t, m, "enter", 0) // Stop
	if m.screen != scrChoose {
		t.Fatalf("expected the confirm, screen=%v", m.screen)
	}
	m = clickOn(t, m, "enter", 0) // Yes

	if vm.State != "stopped" {
		t.Errorf("clicking Yes should stop the VM, state=%s", vm.State)
	}
}
