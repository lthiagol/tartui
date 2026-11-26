package ui

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "left":
		return tea.KeyPressMsg{Code: tea.KeyLeft}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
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
	if !strings.Contains(view, "alpha") || !strings.Contains(view, "4.0G") || !strings.Contains(view, "Machines") || strings.Contains(view, "Quit") {
		t.Errorf("list view missing content:\n%s", view)
	}
}

func TestEnterOpensActionsAndEscGoesBack(t *testing.T) {
	env, m := setup(t)
	env.AddVM(fake.VM{Name: "alpha", State: "running", CPUs: 2, MemBytes: 4 << 30})
	env.HoldImage("alpha")
	m = send(t, m, refreshed{vms: mustList(t, m)})

	m = send(t, m, key("enter"))
	if m.focus != focusDetail || m.mode != dActions || m.cur.Name != "alpha" {
		t.Fatalf("focus=%v mode=%v cur=%q", m.focus, m.mode, m.cur.Name)
	}
	want := []string{actStop, actRestart, actSuspend, actKill}
	if strings.Join(m.actions, ",") != strings.Join(want, ",") {
		t.Errorf("running actions = %v", m.actions)
	}

	m = send(t, m, key("esc"))
	if m.focus != focusList {
		t.Errorf("esc should return to the list, focus=%v", m.focus)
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
	if m.mode != dPrompt {
		t.Fatalf("expected confirm prompt, mode=%v", m.mode)
	}
	m = send(t, m, key("enter"))

	if vm.State != "stopped" {
		t.Errorf("VM state = %s, want stopped", vm.State)
	}
	if m.mode != dActions {
		t.Errorf("after the action the actions should return, mode=%v", m.mode)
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
	if m.mode != dPrompt || m.ch.flow != actStart || m.ch.step != "Profile" {
		t.Fatalf("expected the profile prompt, mode=%v flow=%q step=%q", m.mode, m.ch.flow, m.ch.step)
	}
	// Pick "medium", one row down from the preselected "small".
	m = send(t, m, key("down"))
	m = send(t, m, key("enter"))
	if m.mode != dPrompt || m.ch.step != "Display" {
		t.Fatalf("expected the display prompt, mode=%v step=%q", m.mode, m.ch.step)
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

	if m.mode != dActions {
		t.Fatalf("should stay on actions, mode=%v", m.mode)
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
	if m.focus != focusDetail || m.mode != dActions || m.cur.Name != "alpha" {
		t.Fatalf("a tap should open alpha: focus=%v mode=%v cur=%q", m.focus, m.mode, m.cur.Name)
	}
}

func TestClickingYesRunsTheConfirm(t *testing.T) {
	env, m := sized(t, 100, 26)
	vm := env.AddVM(fake.VM{Name: "alpha", State: "running", CPUs: 2, MemBytes: 4 << 30})
	env.HoldImage("alpha")
	m = send(t, m, refreshed{vms: mustList(t, m)})
	m = clickOn(t, m, target{kind: "vm", index: 0}, "alpha") // select alpha
	m = clickOn(t, m, target{kind: "action", index: 0}, "Stop")
	if m.mode != dPrompt || m.ch.flow != actStop {
		t.Fatalf("expected the stop confirm, mode=%v flow=%q", m.mode, m.ch.flow)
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

	// The phone frame is 16 rows: the header on row 0, the panel from row 1 to
	// 14, and the keybar on row 15. The panel's bottom border is row 14.
	before := m
	m = click(t, m, 5, 14)  // bottom border
	m = click(t, m, 5, 1)   // top border
	m = click(t, m, 45, 15) // keybar, past the buttons
	m = click(t, m, 5, 0)   // header
	if m.focus != before.focus || m.vmList.cursor != before.vmList.cursor || m.mode != before.mode {
		t.Errorf("clicks on the border, header or blank keybar changed the screen: focus=%v cursor=%d", m.focus, m.vmList.cursor)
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
	if !strings.Contains(view, "↑ 4 more") {
		t.Errorf("scrolled list should say 4 more above:\n%s", view)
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
	if m.focus != focusDetail || m.cur.Name != "vm14" {
		t.Errorf("tapping vm14 should open it: focus=%v cur=%q", m.focus, m.cur.Name)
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
	if m.mode != dPrompt || m.ch.flow != actSuspend {
		t.Fatalf("expected the suspend prompt, mode=%v flow=%q", m.mode, m.ch.flow)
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
	if !strings.Contains(view, "2/?") {
		t.Errorf("unknown host totals should show ? against the used value:\n%s", view)
	}
	if strings.Contains(view, "▰") {
		t.Errorf("an unknown total should draw no gauge fill:\n%s", view)
	}
}

// TestEveryScreenFitsTheFrame draws each screen at several sizes. Every frame
// must be exactly the terminal's size, and every click target must lie inside
// it, whatever the content.
func TestEveryScreenFitsTheFrame(t *testing.T) {
	sizes := [][2]int{{40, 16}, {50, 16}, {50, 40}, {80, 24}, {100, 26}, {140, 40}}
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
			"profile": func(m Model) Model {
				m = send(t, m, key("enter")) // open lin
				m = send(t, m, key("down"))  // Restart
				return send(t, m, key("enter"))
			},
			"busy": func(m Model) Model {
				m, _ = m.busy("Starting vm00...", "started", func(*manager.Manager) error { return nil })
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

// frameLines is the frame as text, one entry per row, without colour.
func frameLines(m Model) []string {
	return strings.Split(ansi.Strip(m.View().Content), "\n")
}

// rowWith returns the first frame row that holds every part.
func rowWith(t *testing.T, m Model, parts ...string) string {
	t.Helper()
	for _, l := range frameLines(m) {
		ok := true
		for _, p := range parts {
			if !strings.Contains(l, p) {
				ok = false
				break
			}
		}
		if ok {
			return l
		}
	}
	t.Fatalf("no row holds %q in:\n%s", parts, m.View().Content)
	return ""
}

// twoVMs adds alpha (running, with its host usage held) and beta (stopped).
func twoVMs(env *fake.Env) {
	env.AddVM(fake.VM{Name: "alpha", State: "running", CPUs: 2, MemBytes: 4 << 30})
	env.HoldImage("alpha")
	env.AddVM(fake.VM{Name: "beta", State: "stopped", CPUs: 4, MemBytes: 6 << 30})
}

func TestWideFrameShowsTheListAndTheSelectedDetail(t *testing.T) {
	_, m := sizedWith(t, 100, 30, twoVMs)
	m = send(t, m, refreshed{vms: mustList(t, m)})

	view := m.View().Content
	for _, want := range []string{"Machines", "beta", "alpha"} {
		if !strings.Contains(view, want) {
			t.Fatalf("wide frame misses %q:\n%s", want, view)
		}
	}
	// The detail's top border carries the VM's name and its state.
	top := frameLines(m)[1]
	if !strings.Contains(top, "─ alpha ") || !strings.Contains(top, "running") {
		t.Errorf("detail title row = %q, want alpha and running", top)
	}
	if !strings.Contains(view, "2 vCPU · 4.0 GiB") {
		t.Errorf("spec line missing:\n%s", view)
	}
}

func TestDownOnTheListChangesTheDetail(t *testing.T) {
	_, m := sizedWith(t, 100, 30, twoVMs)
	m = send(t, m, refreshed{vms: mustList(t, m)})
	if m.cur.Name != "alpha" {
		t.Fatalf("the first VM should be on show, cur=%q", m.cur.Name)
	}

	m = send(t, m, key("down"))
	if m.cur.Name != "beta" || m.focus != focusList {
		t.Errorf("down should move the detail to beta and keep the list focus: cur=%q focus=%v", m.cur.Name, m.focus)
	}
	if top := frameLines(m)[1]; !strings.Contains(top, "─ beta ") {
		t.Errorf("detail title row = %q, want beta", top)
	}
}

func TestEnterAndTabFocusTheDetailAndEnterRunsTheAction(t *testing.T) {
	_, m := sizedWith(t, 100, 30, twoVMs)
	m = send(t, m, refreshed{vms: mustList(t, m)})

	m = send(t, m, key("tab"))
	if m.focus != focusDetail {
		t.Fatalf("tab should focus the detail, focus=%v", m.focus)
	}
	m = send(t, m, key("tab"))
	if m.focus != focusList {
		t.Fatalf("tab again should focus the list, focus=%v", m.focus)
	}
	m = send(t, m, key("right"))
	if m.focus != focusDetail {
		t.Fatalf("→ should focus the detail, focus=%v", m.focus)
	}
	m = send(t, m, key("esc"))
	m = send(t, m, key("enter")) // the list's enter focuses the detail too
	if m.focus != focusDetail {
		t.Fatalf("enter should focus the detail, focus=%v", m.focus)
	}

	m = send(t, m, key("right")) // Restart
	if m.actCursor != 1 {
		t.Fatalf("→ should move along the action bar, cursor=%d", m.actCursor)
	}
	m = send(t, m, key("left"))
	m = send(t, m, key("enter")) // Stop: the confirm
	if m.mode != dPrompt || m.ch.flow != actStop {
		t.Errorf("enter should run Stop, mode=%v flow=%q", m.mode, m.ch.flow)
	}
}

func TestFocusedActionBarFillsTheSelectedButton(t *testing.T) {
	_, m := sizedWith(t, 100, 30, twoVMs)
	m = send(t, m, refreshed{vms: mustList(t, m)})

	// The bar is drawn with the detail focused and without it. Only the focused
	// one fills the selected button, so the two differ.
	focused := m.actionBar(60, false, true).String()
	blurred := m.actionBar(60, false, false).String()
	if focused == blurred {
		t.Errorf("the selected button is not filled when the detail has the focus")
	}
}

func TestPromptShowsBreadcrumbAndEscGoesBackOneStep(t *testing.T) {
	env, m := sizedWith(t, 100, 30, func(env *fake.Env) {
		env.AddVM(fake.VM{Name: "alpha", State: "stopped", CPUs: 2, MemBytes: 4 << 30})
	})
	m = send(t, m, refreshed{vms: mustList(t, m)})
	m = send(t, m, key("enter")) // focus alpha's actions
	m = send(t, m, key("enter")) // Start: the profile step
	if !strings.Contains(flat(m.View().Content), "alpha › Start › Profile") {
		t.Fatalf("profile step should show its breadcrumb:\n%s", m.View().Content)
	}

	m = send(t, m, key("enter")) // profile: the display step
	if m.ch.step != "Display" || !strings.Contains(flat(m.View().Content), "alpha › Start › Display") {
		t.Fatalf("display step: step=%q\n%s", m.ch.step, m.View().Content)
	}

	m = send(t, m, key("esc")) // back to the profile step
	if m.ch.step != "Profile" || !strings.Contains(flat(m.View().Content), "alpha › Start › Profile") {
		t.Fatalf("esc from display should go back to profile, step=%q", m.ch.step)
	}
	if m.mode != dPrompt {
		t.Errorf("still in the flow after one esc, mode=%v", m.mode)
	}

	m = send(t, m, key("esc")) // no step before it: the actions
	if m.mode != dActions || m.focus != focusDetail {
		t.Errorf("esc from the first step should show the actions, mode=%v focus=%v", m.mode, m.focus)
	}
	if env.VMs["alpha"].State != "stopped" {
		t.Errorf("backing out must not change the VM")
	}
}

func TestPhoneDetailStacksActionsAndEscPops(t *testing.T) {
	_, m := sizedWith(t, 50, 40, twoVMs)
	m = send(t, m, refreshed{vms: mustList(t, m)})
	if !strings.Contains(flat(m.View().Content), "Machines") {
		t.Fatalf("the phone opens on the list")
	}

	m = send(t, m, key("enter")) // push alpha's detail
	if m.focus != focusDetail || strings.Contains(m.View().Content, "Machines") {
		t.Fatalf("enter should push the detail, focus=%v", m.focus)
	}
	stop := rowWith(t, m, "■ Stop")
	restart := rowWith(t, m, "■ Restart")
	if stop == restart {
		t.Errorf("actions should be stacked one per row")
	}

	m = clickOn(t, m, target{kind: "action", index: 1}, "Restart")
	if m.mode != dPrompt || m.ch.flow != actRestart || m.ch.step != "Profile" {
		t.Fatalf("tapping Restart should start its profile step: mode=%v flow=%q step=%q", m.mode, m.ch.flow, m.ch.step)
	}
	m = send(t, m, key("esc")) // back to the actions
	m = send(t, m, key("esc")) // back to the list
	if m.focus != focusList || !strings.Contains(flat(m.View().Content), "Machines") {
		t.Errorf("esc should pop back to the list, focus=%v", m.focus)
	}
}

func TestKeybarHintsAreClickable(t *testing.T) {
	_, m := sizedWith(t, 100, 30, twoVMs)
	m = send(t, m, refreshed{vms: mustList(t, m)})

	m = clickOn(t, m, target{kind: "key", key: "tab"}, "focus")
	if m.focus != focusDetail {
		t.Errorf("the tab hint should focus the detail, focus=%v", m.focus)
	}
}

func TestToastShowsTheResultThenExpires(t *testing.T) {
	env, m := sizedWith(t, 100, 30, twoVMs)
	clock := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return clock }
	m = send(t, m, refreshed{vms: mustList(t, m)})

	m = send(t, m, key("enter")) // alpha's actions
	m = send(t, m, key("enter")) // Stop: the confirm
	m = send(t, m, key("enter")) // Yes
	if env.VMs["alpha"].State != "stopped" {
		t.Fatalf("alpha should be stopped")
	}
	if !strings.Contains(flat(m.View().Content), "✓ alpha stopped") {
		t.Fatalf("the result should show on the keybar:\n%s", m.View().Content)
	}

	clock = clock.Add(4 * time.Second)
	m = send(t, m, tickMsg{})
	if !strings.Contains(flat(m.View().Content), "✓ alpha stopped") {
		t.Errorf("the toast should last until 5 s have passed")
	}

	clock = clock.Add(time.Second)
	m = send(t, m, tickMsg{})
	if strings.Contains(flat(m.View().Content), "✓ alpha") {
		t.Errorf("the toast should be gone after 5 s:\n%s", m.View().Content)
	}
}

func TestActivityKeepsTheNewestLinesWhenTheyOverflow(t *testing.T) {
	env, m := sizedWith(t, 100, 26, func(env *fake.Env) {
		env.AddVM(fake.VM{Name: "alpha", State: "stopped", CPUs: 2, MemBytes: 4 << 30})
	})
	m = send(t, m, refreshed{vms: mustList(t, m)})
	_ = env
	var notes []string
	for i := 0; i < 30; i++ {
		notes = append(notes, fmt.Sprintf("note %02d", i))
	}
	m.setNotes("alpha", notes...)

	view := m.View().Content
	if !strings.Contains(view, "earlier") {
		t.Fatalf("overflowing notes should say how many are earlier:\n%s", view)
	}
	if !strings.Contains(view, "note 29") || strings.Contains(view, "note 00") {
		t.Errorf("the newest note should show and the oldest should not:\n%s", view)
	}
}

func TestRunningVMShowsHostGaugesAndDashWhileUnknown(t *testing.T) {
	_, m := sizedWith(t, 100, 30, twoVMs)
	m = send(t, m, refreshed{vms: mustList(t, m)}) // no usage yet
	view := m.View().Content
	if !strings.Contains(view, "host CPU") || !strings.Contains(view, "—") {
		t.Errorf("a running VM without usage should show the gauges with a dash:\n%s", view)
	}
	if strings.Contains(view, "12.5%") {
		t.Errorf("no usage was read, yet the detail shows it")
	}
}

// TestDetailRebuildsItsActionsWhenAPromptIsLeft is the R2 review's D1: a refresh
// during a prompt changes the VM's state, and leaving the prompt shows the
// actions of that state.
func TestDetailRebuildsItsActionsWhenAPromptIsLeft(t *testing.T) {
	env, m := sizedWith(t, 100, 26, twoVMs)
	m = send(t, m, refreshed{vms: mustList(t, m)})
	m = send(t, m, key("enter")) // focus alpha
	m = send(t, m, key("down"))  // Restart
	m = send(t, m, key("down"))  // Suspend
	m = send(t, m, key("enter")) // the suspend confirm
	if m.mode != dPrompt || m.ch.flow != actSuspend {
		t.Fatalf("expected the suspend confirm, mode=%v flow=%q", m.mode, m.ch.flow)
	}

	env.VMs["alpha"].State = "stopped" // the guest shut down meanwhile
	m = send(t, m, tickMsg{})
	if m.mode != dPrompt {
		t.Fatalf("a refresh should not end the prompt, mode=%v", m.mode)
	}

	m = send(t, m, key("esc"))
	if m.mode != dActions {
		t.Fatalf("esc should leave the prompt, mode=%v", m.mode)
	}
	if strings.Join(m.actions, ",") != actStart {
		t.Errorf("actions after esc = %v, want those of a stopped VM", m.actions)
	}
}

// TestRemovedVMDuringAPromptReturnsToTheList covers a refresh that finds the VM
// the prompt is for has gone.
func TestRemovedVMDuringAPromptReturnsToTheList(t *testing.T) {
	env, m := sizedWith(t, 50, 40, func(env *fake.Env) {
		env.AddVM(fake.VM{Name: "alpha", State: "stopped", CPUs: 2, MemBytes: 4 << 30})
	})
	m = send(t, m, refreshed{vms: mustList(t, m)})
	m = send(t, m, key("enter")) // push alpha
	m = send(t, m, key("enter")) // Start: the profile prompt
	if m.mode != dPrompt {
		t.Fatalf("expected the profile prompt, mode=%v", m.mode)
	}

	delete(env.VMs, "alpha")
	m = send(t, m, tickMsg{})
	if m.focus != focusList || m.mode != dActions {
		t.Fatalf("a removed VM should leave the flow for the list: focus=%v mode=%v", m.focus, m.mode)
	}
	if !strings.Contains(flat(m.View().Content), "alpha was removed.") {
		t.Errorf("the list should say alpha was removed:\n%s", m.View().Content)
	}
}

// TestListDoesNotTakeClicksDuringAPrompt: the list stays drawn beside a prompt
// on a wide terminal, but a click on it changes nothing until the prompt ends.
func TestListDoesNotTakeClicksDuringAPrompt(t *testing.T) {
	_, m := sizedWith(t, 100, 30, twoVMs)
	m = send(t, m, refreshed{vms: mustList(t, m)})
	m = send(t, m, key("enter")) // alpha's actions
	m = send(t, m, key("down"))  // Restart
	m = send(t, m, key("enter")) // the profile step of Restart
	if m.mode != dPrompt {
		t.Fatalf("expected a prompt, mode=%v", m.mode)
	}

	m = clickOn(t, m, target{kind: "vm", index: 1}, "beta")
	if m.cur.Name != "alpha" || m.mode != dPrompt {
		t.Errorf("a click on the list during a prompt should do nothing: cur=%q mode=%v", m.cur.Name, m.mode)
	}
}

// longWarnings wrap to more lines than a 40x16 prompt has room for, so a prompt
// that shows them must cut some.
var longWarnings = []string{
	"Tart cannot resume a suspended linux VM: snapshot restore is macOS-only.",
	"Suspending still stops the VM cleanly, but the snapshot cannot be resumed.",
	"The profile file was read before this VM was last started, so it may be out of date.",
	"Another VM on this host is using most of its memory right now, so boots may be slow.",
}

// checkPromptShows fails unless the prompt draws its question and a click
// target for each option. Options that the list has scrolled out of view have
// no target, but the cursor's option always does.
func checkPromptShows(t *testing.T, m Model, question string) {
	t.Helper()
	if m.mode != dPrompt {
		t.Fatalf("expected a prompt, mode=%v", m.mode)
	}
	view := m.View().Content
	if !strings.Contains(flat(view), question) {
		t.Errorf("question %q is not drawn:\n%s", question, view)
	}
	plain := ansi.Strip(view)
	scrolled := strings.Contains(plain, "↑ ") || strings.Contains(plain, "↓ ")
	frame := m.render()
	for i, o := range m.ch.opts {
		if _, ok := frame.find(target{kind: "opt", index: i}); ok {
			continue
		}
		if m.ch.yesNo() || i == m.ch.list.cursor || !scrolled {
			t.Errorf("option %d (%s) has no click target:\n%s", i, o.label, view)
		}
	}
}

// TestShortScreensKeepEveryOptionAndTheQuestion covers the prompts at the
// phone sizes, where a prompt's warnings used to push the options out of the pane.
func TestShortScreensKeepEveryOptionAndTheQuestion(t *testing.T) {
	stopped := func(env *fake.Env) {
		env.AddVM(fake.VM{Name: "alpha", State: "stopped", CPUs: 2, MemBytes: 4 << 30})
	}
	running := func(env *fake.Env) {
		env.AddVM(fake.VM{Name: "alpha", State: "running", CPUs: 2, MemBytes: 4 << 30})
		env.HoldImage("alpha")
	}
	kinds := []struct {
		name     string
		prep     func(env *fake.Env)
		open     func(t *testing.T, m Model) Model
		question string
	}{
		{"profile", stopped, func(t *testing.T, m Model) Model {
			m = send(t, m, key("enter"))    // open alpha
			return send(t, m, key("enter")) // Start
		}, "Resources for this boot"},
		{"display", stopped, func(t *testing.T, m Model) Model {
			m = send(t, m, key("enter"))    // open alpha
			m = send(t, m, key("enter"))    // Start
			return send(t, m, key("enter")) // the default profile
		}, "Display is fixed until the next boot"},
		{"yes/no with warnings", running, func(t *testing.T, m Model) Model {
			m = send(t, m, key("enter")) // open alpha
			m, _ = m.confirm(actStop, strings.Join(longWarnings, "\n")+"\nShut down alpha?", true, func(m Model) (Model, tea.Cmd) {
				return m.toActions()
			})
			return m
		}, "Shut down alpha?"},
		{"budget confirm", func(env *fake.Env) {
			env.CPUCount = 3 // two vCPU of three are over the budget
			stopped(env)
		}, func(t *testing.T, m Model) Model {
			m = send(t, m, key("enter"))    // open alpha
			m = send(t, m, key("enter"))    // Start
			m = send(t, m, key("enter"))    // the default profile
			return send(t, m, key("enter")) // headless: the budget check
		}, "Start alpha anyway?"},
		{"scrolled list", stopped, func(t *testing.T, m Model) Model {
			m = send(t, m, key("enter")) // open alpha
			var opts []option
			for i := 0; i < 12; i++ {
				opts = append(opts, option{label: fmt.Sprintf("choice %02d", i), value: fmt.Sprint(i)})
			}
			m.warns = longWarnings
			m, _ = m.ask(prompt{
				flow: actStart, step: "Profile", title: "Pick one", opts: opts,
				list: listView{cursor: 11},
				next: func(m Model, v string) (Model, tea.Cmd) { return m.toActions() },
			})
			return m
		}, "Pick one"},
	}
	for _, sz := range [][2]int{{40, 16}, {50, 16}} {
		for _, k := range kinds {
			env, m := sizedWith(t, sz[0], sz[1], k.prep)
			m = send(t, m, refreshed{vms: mustList(t, m)})
			m = k.open(t, m)
			name := fmt.Sprintf("%dx%d %s", sz[0], sz[1], k.name)
			if m.mode != dPrompt {
				t.Fatalf("%s: expected a prompt, mode=%v\n%s", name, m.mode, m.View().Content)
			}
			checkPromptShows(t, m, k.question)
			if k.name == "yes/no with warnings" && !strings.Contains(flat(m.View().Content), "more lines") {
				t.Errorf("%s: the warnings do not fit and should say how many lines are cut:\n%s", name, m.View().Content)
			}
			_ = env
		}
	}
}

// TestPhoneKeybarLeadsWithBackAndDropsTheMoveHints: the move hints are not taps,
// so a phone leaves them out, and the back button comes first.
func TestPhoneKeybarLeadsWithBackAndDropsTheMoveHints(t *testing.T) {
	_, m := sizedWith(t, 40, 16, twoVMs)
	m = send(t, m, refreshed{vms: mustList(t, m)})
	m = send(t, m, key("enter")) // open alpha
	keys := frameLines(m)[15]
	for _, want := range []string{"⏎ run", "r refresh", "q quit", "‹ back"} {
		if !strings.Contains(keys, want) {
			t.Errorf("actions keybar %q misses %q", keys, want)
		}
	}
	if strings.Contains(keys, "move") {
		t.Errorf("the phone keybar shows a move hint that is not a tap: %q", keys)
	}
	if strings.Index(keys, "‹ back") > strings.Index(keys, "⏎ run") {
		t.Errorf("back should lead the phone keybar: %q", keys)
	}

	m = send(t, m, key("enter")) // Stop: the confirm
	keys = frameLines(m)[15]
	if !strings.Contains(keys, "‹ back") || !strings.Contains(keys, "⏎ choose") || strings.Contains(keys, "move") {
		t.Errorf("prompt keybar = %q, want back and choose only", keys)
	}
	if strings.Index(keys, "‹ back") > strings.Index(keys, "⏎ choose") {
		t.Errorf("back should lead the prompt keybar: %q", keys)
	}
	if _, ok := m.render().find(target{kind: "key", key: "esc"}); !ok {
		t.Fatalf("the confirm prompt has no esc key target at 40x16")
	}
	m = clickOn(t, m, target{kind: "key", key: "esc"}, "back")
	if m.mode != dActions {
		t.Errorf("tapping back in the confirm should leave it, mode=%v", m.mode)
	}
}

// TestKeybarKeepsTheBackTapWithALongErrorToast: the toast takes what the hints
// leave, so a long error does not hide the back button.
func TestKeybarKeepsTheBackTapWithALongErrorToast(t *testing.T) {
	_, m := sizedWith(t, 40, 16, twoVMs)
	m = send(t, m, refreshed{vms: mustList(t, m)})
	m = send(t, m, key("enter")) // open alpha
	long := errors.New("tart run failed: " + strings.Repeat("the disk is locked by another process ", 3))
	m = send(t, m, opDone{err: long, fresh: refreshed{vms: mustList(t, m)}, past: "started"})
	if _, ok := m.render().find(target{kind: "key", key: "esc"}); !ok {
		t.Errorf("actions with a long error toast have no back target")
	}

	m = send(t, m, key("enter")) // Stop: the confirm
	if _, ok := m.render().find(target{kind: "key", key: "esc"}); !ok {
		t.Errorf("a prompt with a long error toast has no back target")
	}

	// At 50 columns the long error has no whole form that fits, so it shrinks to
	// its glyph: never a cut word.
	_, m = sizedWith(t, 50, 16, twoVMs)
	m = send(t, m, refreshed{vms: mustList(t, m)})
	m = send(t, m, key("enter")) // open alpha
	m = send(t, m, opDone{err: long, fresh: refreshed{vms: mustList(t, m)}, past: "started"})
	if keys := frameLines(m)[15]; !strings.HasSuffix(strings.TrimRight(keys, " "), "✗") || strings.Contains(keys, "…") {
		t.Errorf("a long error toast should shrink to its glyph on the keybar: %q", keys)
	}
}

// TestUpdatedAgeKeepsEveryDigitAndTheSuffix: the wide keybar shows the time
// since the last read in full, from seconds up to minutes.
func TestUpdatedAgeKeepsEveryDigitAndTheSuffix(t *testing.T) {
	_, m := sizedWith(t, 100, 30, twoVMs)
	clock := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return clock }
	m = send(t, m, refreshed{vms: mustList(t, m)})
	for _, c := range []struct {
		ago  time.Duration
		want string
	}{
		{10 * time.Second, "updated 10s ago"},
		{59 * time.Second, "updated 59s ago"},
		{60 * time.Second, "updated 1m ago"},
		{5 * time.Minute, "updated 5m ago"},
	} {
		clock = time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC).Add(c.ago)
		keys := frameLines(m)[29] // drawing reads the clock; no read of the VMs
		if !strings.HasSuffix(strings.TrimRight(keys, " "), c.want) {
			t.Errorf("after %v the keybar should end %q: %q", c.ago, c.want, keys)
		}
	}
}

// keybarState is a model at w x h with the keybar in one state: a read 10 s
// ago, a refresh in progress, the result of starting alpha, or a failed run. The
// detail is focused when detail is set. It returns the forms the keybar's right
// side may take, longest first.
func keybarState(t *testing.T, w, h int, detail bool, state string) (Model, []string) {
	t.Helper()
	_, m := sizedWith(t, w, h, twoVMs)
	clock := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return clock }
	m = send(t, m, refreshed{vms: mustList(t, m)})
	if detail {
		if w < phoneBreak {
			m = send(t, m, key("enter")) // open alpha
		} else {
			m = send(t, m, key("tab"))
		}
	}
	switch state {
	case "updated":
		clock = clock.Add(10 * time.Second)
		return m, []string{"updated 10s ago", "⟳ 10s"}
	case "refreshing":
		m.inflight = true
		spin := strings.TrimSpace(m.spin.View())
		return m, []string{spin + " updating", spin}
	case "success":
		m = send(t, m, opDone{vm: "alpha", past: "started", fresh: refreshed{vms: mustList(t, m)}})
		return m, []string{"✓ alpha started", "✓ alpha", "✓"}
	default:
		m = send(t, m, opDone{err: errors.New("tart run failed: the disk is locked"), fresh: refreshed{vms: mustList(t, m)}})
		return m, []string{"✗ tart run failed: the disk is locked", "✗"}
	}
}

// TestKeybarRightSideIsWholeOrAbsent: at each size, focus and state, the
// keybar's right side is drawn whole in one of its forms or left out, never cut,
// and the hints a tap presses stay on the keybar. At 100 columns the full form fits.
func TestKeybarRightSideIsWholeOrAbsent(t *testing.T) {
	for _, sz := range []struct{ w, h int }{{40, 16}, {50, 20}, {100, 30}} {
		for _, detail := range []bool{false, true} {
			for _, state := range []string{"updated", "refreshing", "success", "error"} {
				name := fmt.Sprintf("%dx%d detail=%v %s", sz.w, sz.h, detail, state)
				t.Run(name, func(t *testing.T) {
					m, forms := keybarState(t, sz.w, sz.h, detail, state)
					row := strings.TrimRight(frameLines(m)[sz.h-1], " ")
					whole := false
					for _, f := range forms {
						if strings.HasSuffix(row, f) {
							whole = true
							if i := len(row) - len(f); i == 0 || row[i-1] != ' ' {
								t.Errorf("the right side %q touches the hints: %q", f, row)
							}
							break
						}
					}
					if !whole && !strings.HasSuffix(row, "q quit") {
						t.Errorf("the right side is neither whole nor absent: %q", row)
					}
					if sz.w >= phoneBreak && !strings.HasSuffix(row, forms[0]) {
						t.Errorf("at %d columns the full form %q should fit: %q", sz.w, forms[0], row)
					}
					if !strings.Contains(row, "q quit") {
						t.Errorf("the quit hint is missing: %q", row)
					}
					if detail && !strings.Contains(row, "back") {
						t.Errorf("the back hint is missing: %q", row)
					}
				})
			}
		}
	}
}

// TestToastShowsItsShortFormOnAPhone: a result too long for the keybar shows as
// the glyph and the VM name, not cut mid-word.
func TestToastShowsItsShortFormOnAPhone(t *testing.T) {
	_, m := sizedWith(t, 40, 16, func(env *fake.Env) {
		env.AddVM(fake.VM{Name: "Edd", State: "stopped", CPUs: 2, MemBytes: 4 << 30})
	})
	m = send(t, m, refreshed{vms: mustList(t, m)})
	m = send(t, m, key("enter")) // open Edd
	m = send(t, m, opDone{vm: "Edd", past: "started", fresh: refreshed{vms: mustList(t, m)}})
	keys := strings.TrimRight(frameLines(m)[15], " ")
	if !strings.HasSuffix(keys, "✓ Edd") {
		t.Errorf("the toast should shrink to %q on a phone: %q", "✓ Edd", keys)
	}
	if strings.Contains(keys, "s…") || strings.Contains(keys, "started") {
		t.Errorf("the toast should not be cut mid-word: %q", keys)
	}
}

// TestBusyCtrlCHintIsNotATap: a stray tap on the busy keybar must not quit, but
// ctrl+c still does.
func TestBusyCtrlCHintIsNotATap(t *testing.T) {
	_, m := sizedWith(t, 100, 30, twoVMs)
	m = send(t, m, refreshed{vms: mustList(t, m)})
	m = send(t, m, key("enter")) // alpha
	m, _ = m.busy("Stopping alpha...", "stopped", func(*manager.Manager) error { return nil })
	if m.mode != dBusy {
		t.Fatalf("expected the busy screen, mode=%v", m.mode)
	}
	keys := frameLines(m)[29]
	if !strings.Contains(keys, "ctrl+c") || !strings.Contains(keys, "quit") {
		t.Fatalf("busy keybar = %q, want the ctrl+c quit hint", keys)
	}
	if _, ok := m.render().find(target{kind: "key", key: "ctrl+c"}); ok {
		t.Errorf("the ctrl+c hint is a click target while an operation runs")
	}
	w, _ := m.size()
	for x := 0; x < w; x++ {
		m = click(t, m, x, 29)
	}
	if m.mode != dBusy || m.op == nil {
		t.Errorf("a tap on the keybar changed the busy screen: mode=%v", m.mode)
	}

	_, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if cmd == nil {
		t.Fatal("ctrl+c should still quit during an operation")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Errorf("ctrl+c did not quit")
	}
}

// TestCursorStaysOnTheSameActionWhenTheSetChanges: a refresh that changes the
// action set keeps the cursor on the same action when it still exists, and
// otherwise goes to the first.
func TestCursorStaysOnTheSameActionWhenTheSetChanges(t *testing.T) {
	env, m := sizedWith(t, 100, 30, twoVMs)
	m = send(t, m, refreshed{vms: mustList(t, m)})
	m = send(t, m, key("enter")) // alpha's actions: Stop, Restart, Suspend, Kill
	m = send(t, m, key("right")) // Restart
	env.VMs["alpha"].State = "suspended"
	m = send(t, m, refreshed{vms: mustList(t, m)})
	if strings.Join(m.actions, ",") != strings.Join([]string{actUnsuspend, actStop, actKill}, ",") {
		t.Fatalf("actions after suspend = %v", m.actions)
	}
	if m.actCursor != 0 {
		t.Errorf("Restart is gone: the cursor should be on index 0 (Unsuspend), got %d", m.actCursor)
	}

	m = send(t, m, key("right")) // Stop
	env.VMs["alpha"].State = "running"
	m = send(t, m, refreshed{vms: mustList(t, m)})
	if m.actions[m.actCursor] != actStop {
		t.Errorf("the cursor should stay on Stop, on %q", m.actions[m.actCursor])
	}
}

// TestStopAndRestartReadTheStateWhenConfirmed: the VM can change state while the
// confirm is up. The operation takes the state it has when it is launched.
func TestStopAndRestartReadTheStateWhenConfirmed(t *testing.T) {
	env, m := sizedWith(t, 100, 30, twoVMs)
	m = send(t, m, refreshed{vms: mustList(t, m)})

	m = send(t, m, key("enter")) // alpha
	m = send(t, m, key("enter")) // Stop: the confirm
	env.VMs["alpha"].State = "stopped"
	m = send(t, m, tickMsg{})    // the VM stopped meanwhile
	m = send(t, m, key("enter")) // Yes
	if got := lastStop(env); got != "stop --timeout 5 alpha" {
		t.Errorf("Stop ran as %q, want the stopped VM's timeout", got)
	}

	env.VMs["alpha"].State = "running"
	m = send(t, m, refreshed{vms: mustList(t, m)})
	m = send(t, m, key("down"))  // Restart
	m = send(t, m, key("enter")) // Restart: the profile step
	m = send(t, m, key("enter")) // the default profile
	m = send(t, m, key("enter")) // headless: the confirm
	if m.mode != dPrompt || m.ch.flow != actRestart || m.ch.step != "Confirm" {
		t.Fatalf("expected the restart confirm, mode=%v flow=%q step=%q", m.mode, m.ch.flow, m.ch.step)
	}
	env.VMs["alpha"].State = "stopped"
	m = send(t, m, tickMsg{})
	m = send(t, m, key("enter")) // Yes
	if got := lastStop(env); got != "stop --timeout 5 alpha" {
		t.Errorf("Restart stopped the VM as %q, want the stopped VM's timeout", got)
	}
}

// lastStop is the last stop call the fake tart got.
func lastStop(env *fake.Env) string {
	last := ""
	for _, c := range env.Calls {
		if strings.HasPrefix(c, "stop ") {
			last = c
		}
	}
	return last
}

// TestResizeKeepsAPromptAndItsBack: a prompt opened on a wide terminal stays
// usable when the terminal becomes a phone and back.
func TestResizeKeepsAPromptAndItsBack(t *testing.T) {
	_, m := sizedWith(t, 100, 30, twoVMs)
	m = send(t, m, refreshed{vms: mustList(t, m)})
	m = send(t, m, key("down"))  // beta, which is stopped
	m = send(t, m, key("enter")) // focus beta's actions
	m = send(t, m, key("enter")) // Start: the profile step
	if m.mode != dPrompt || m.ch.step != "Profile" {
		t.Fatalf("expected the profile step, mode=%v step=%q", m.mode, m.ch.step)
	}

	m = send(t, m, tea.WindowSizeMsg{Width: 50, Height: 40})
	checkPromptShows(t, m, "Resources for this boot")
	if _, ok := m.render().find(target{kind: "key", key: "esc"}); !ok {
		t.Errorf("at 50x40 the prompt has no back target")
	}

	m = send(t, m, tea.WindowSizeMsg{Width: 100, Height: 30})
	checkPromptShows(t, m, "Resources for this boot")
	if !strings.Contains(flat(m.View().Content), "Machines") {
		t.Errorf("back at 100x30 the list should be drawn beside the prompt:\n%s", m.View().Content)
	}

	m = send(t, m, key("esc")) // out of the profile step
	if m.mode != dActions || m.focus != focusDetail || m.cur.Name != "beta" {
		t.Errorf("esc should show beta's actions: mode=%v focus=%v cur=%q", m.mode, m.focus, m.cur.Name)
	}
	if top := frameLines(m)[1]; !strings.Contains(top, "─ beta ") {
		t.Errorf("detail title row = %q, want beta", top)
	}
}
