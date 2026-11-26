package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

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
	return setupWith(t, nil)
}

// setupWith is setup with the fake environment prepared first, for tests whose
// host totals or VMs must be in place before the UI reads them. The refresh
// timer is off: a test sends tickMsg itself.
func setupWith(t *testing.T, prep func(env *fake.Env)) (*fake.Env, Model) {
	t.Helper()
	home := t.TempDir()
	env := fake.New(home)
	if prep != nil {
		prep(env)
	}
	mgr := env.Manager(filepath.Join(home, "cfg"), filepath.Join(home, "logs"))
	m := New(mgr)
	m.every = 0
	m = drain(t, m, m.Init())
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
	return sizedWith(t, w, h, nil)
}

// sizedWith is sized with the fake environment prepared first (see setupWith).
func sizedWith(t *testing.T, w, h int, prep func(env *fake.Env)) (*fake.Env, Model) {
	t.Helper()
	env, m := setupWith(t, prep)
	m = send(t, m, tea.WindowSizeMsg{Width: w, Height: h})
	return env, m
}

// clickOn clicks the target tg as the frame has it drawn. The text under the
// target must contain want, so the test also checks that the click lands on
// the thing it names.
func clickOn(t *testing.T, m Model, tg target, want string) Model {
	t.Helper()
	frame := m.render()
	ht, ok := frame.find(tg)
	if !ok {
		t.Fatalf("no click target %+v on screen:\n%s", tg, frame.String())
	}
	under := ansi.Strip(ansi.Cut(frame.lines[ht.y0], ht.x0, ht.x1))
	if !strings.Contains(under, want) {
		t.Fatalf("target %+v is drawn over %q, want %q", tg, under, want)
	}
	return click(t, m, ht.x0, ht.y0)
}

// click sends a left click at cell (x, y) and runs what it starts.
func click(t *testing.T, m Model, x, y int) Model {
	t.Helper()
	next, cmd := m.Update(tea.MouseClickMsg(tea.Mouse{X: x, Y: y, Button: tea.MouseLeft}))
	return drain(t, next.(Model), cmd)
}

// flat is the frame's text with the borders and line breaks taken out, so a
// phrase that wrapping split over lines can still be found.
func flat(view string) string {
	var words []string
	for _, l := range strings.Split(ansi.Strip(view), "\n") {
		words = append(words, strings.Fields(strings.ReplaceAll(l, "│", " "))...)
	}
	return strings.Join(words, " ")
}

// addVMs registers n stopped VMs named vm00, vm01, ... The names are padded so
// the list, which sorts by name, keeps them in index order.
func addVMs(env *fake.Env, n int) {
	for i := 0; i < n; i++ {
		env.AddVM(fake.VM{Name: fmt.Sprintf("vm%02d", i), State: "stopped", CPUs: 2, MemBytes: 4 << 30})
	}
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

	m = clickOn(t, m, target{kind: "vm", index: 0}, "alpha")
	if m.screen != scrActions || m.cur.Name != "alpha" {
		t.Fatalf("click should open alpha: screen=%v cur=%q", m.screen, m.cur.Name)
	}
}

func TestClickingYesRunsTheConfirm(t *testing.T) {
	env, m := sized(t, 100, 26)
	vm := env.AddVM(fake.VM{Name: "alpha", State: "running", CPUs: 2, MemBytes: 4 << 30})
	env.HoldImage("alpha")
	m = send(t, m, refreshed{vms: mustList(t, m)})
	m = clickOn(t, m, target{kind: "vm", index: 0}, "alpha") // open alpha
	m = clickOn(t, m, target{kind: "action", index: 0}, "Stop")
	if m.screen != scrChoose {
		t.Fatalf("expected the confirm, screen=%v", m.screen)
	}
	m = clickOn(t, m, target{kind: "opt", index: 0}, "Yes")

	if vm.State != "stopped" {
		t.Errorf("clicking Yes should stop the VM, state=%s", vm.State)
	}
}

func TestClicksOnBorderAndBlankFooterDoNothing(t *testing.T) {
	env, m := sized(t, 50, 16)
	addVMs(env, 15)
	m = send(t, m, refreshed{vms: mustList(t, m)})

	// The phone frame is 16 rows: header, the panel from row 1 to 13, the list's
	// status line on row 14, keybar on row 15. The panel's bottom border is row 13.
	before := m
	m = click(t, m, 5, 13)  // bottom border
	m = click(t, m, 5, 14)  // status line, empty
	m = click(t, m, 45, 15) // keybar, past the buttons
	if m.screen != before.screen || m.vmList.cursor != before.vmList.cursor {
		t.Errorf("clicks on the border or the blank keybar changed the screen: screen=%v cursor=%d", m.screen, m.vmList.cursor)
	}
}

func TestListScrollsWithCursor(t *testing.T) {
	env, m := sized(t, 50, 16)
	addVMs(env, 15)
	m = send(t, m, refreshed{vms: mustList(t, m)})

	for i := 0; i < 14; i++ {
		m = send(t, m, key("down"))
	}
	view := m.View().Content
	if !strings.Contains(view, "vm14") {
		t.Fatalf("cursor row vm14 is not drawn:\n%s", view)
	}
	if !strings.Contains(view, "↑ 5 more") {
		t.Errorf("scrolled list should say 5 more above:\n%s", view)
	}
	if strings.Contains(view, "vm00") {
		t.Errorf("vm00 is scrolled out of view but still drawn:\n%s", view)
	}

	// Rows that are scrolled out have no click target.
	frame := m.render()
	if _, ok := frame.find(target{kind: "vm", index: 0}); ok {
		t.Errorf("scrolled-out vm00 still has a click target")
	}
	if _, ok := frame.find(target{kind: "vm", index: 14}); !ok {
		t.Errorf("visible vm14 has no click target")
	}
	m = clickOn(t, m, target{kind: "vm", index: 14}, "vm14")
	if m.screen != scrActions || m.cur.Name != "vm14" {
		t.Errorf("clicking vm14 should open it: screen=%v cur=%q", m.screen, m.cur.Name)
	}
}

func TestSuspendWarningWrapsInFull(t *testing.T) {
	env, m := sized(t, 50, 40)
	env.AddVM(fake.VM{Name: "lin", State: "running", OS: "linux", CPUs: 2, MemBytes: 4 << 30})
	env.HoldImage("lin")
	m = send(t, m, refreshed{vms: mustList(t, m)})
	m = send(t, m, key("enter")) // open lin
	m = send(t, m, key("down"))  // Restart
	m = send(t, m, key("down"))  // Suspend
	m = send(t, m, key("enter")) // the suspend confirm
	if m.screen != scrChoose {
		t.Fatalf("expected the suspend prompt, screen=%v", m.screen)
	}

	view := m.View().Content
	text := flat(view)
	for _, want := range []string{
		"Tart cannot resume a suspended linux VM: snapshot restore is macOS-only.",
		"Suspending still stops the VM cleanly, but the snapshot cannot be resumed.",
		"Suspend lin?",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("prompt is missing %q in full:\n%s", want, view)
		}
	}
}

func TestUnknownHostTotalsShowUnknown(t *testing.T) {
	env, m := sizedWith(t, 100, 26, func(env *fake.Env) { env.CPUCount, env.Mem = 0, 0 })
	env.AddVM(fake.VM{Name: "alpha", State: "running", CPUs: 2, MemBytes: 4 << 30})
	env.HoldImage("alpha")
	m = send(t, m, refreshed{vms: mustList(t, m)})

	view := m.View().Content
	if !strings.Contains(view, "host unknown CPU") || !strings.Contains(view, "unknown") {
		t.Errorf("unknown host totals should say unknown:\n%s", view)
	}
	if !strings.Contains(view, "2/unknown") {
		t.Errorf("the vCPU bar should show the value against unknown:\n%s", view)
	}
}

// TestEveryScreenFitsTheFrame draws each screen at several sizes. Every frame
// must be exactly the terminal's size, and every click target must lie inside
// it, whatever the content.
func TestEveryScreenFitsTheFrame(t *testing.T) {
	sizes := [][2]int{{40, 16}, {50, 16}, {50, 40}, {80, 24}, {100, 26}}
	for _, sz := range sizes {
		w, h := sz[0], sz[1]
		env, m := sized(t, w, h)
		addVMs(env, 15)
		env.AddVM(fake.VM{Name: "lin", State: "running", OS: "linux", CPUs: 2, MemBytes: 4 << 30})
		env.HoldImage("lin")
		m = send(t, m, refreshed{vms: mustList(t, m)})

		screens := map[string]func(Model) Model{
			"list": func(m Model) Model { return m },
			"actions": func(m Model) Model {
				return send(t, m, key("enter"))
			},
			"prompt": func(m Model) Model {
				m = send(t, m, key("enter")) // open lin
				m = send(t, m, key("down"))
				m = send(t, m, key("down"))
				return send(t, m, key("enter")) // suspend confirm
			},
			"busy": func(m Model) Model {
				m, _ = m.busy("Starting vm00...", func(*manager.Manager) error { return nil })
				return m
			},
		}
		for name, open := range screens {
			s := open(m)
			frame := s.render()
			lines := strings.Split(s.View().Content, "\n")
			if len(lines) != h {
				t.Errorf("%dx%d %s: frame is %d lines, want %d", w, h, name, len(lines), h)
			}
			for i, l := range lines {
				if lw := lipgloss.Width(l); lw > w {
					t.Errorf("%dx%d %s: line %d is %d cells wide: %q", w, h, name, i, lw, l)
				}
			}
			for _, ht := range frame.hits {
				if ht.x0 < 0 || ht.y0 < 0 || ht.x1 > w || ht.y1 > h {
					t.Errorf("%dx%d %s: target %+v lies outside the frame", w, h, name, ht)
				}
			}
		}
	}
}
