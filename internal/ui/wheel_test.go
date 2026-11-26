package ui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"tartui/internal/fake"
	"tartui/internal/manager"
)

// wheelAt turns the wheel one notch, up or down, over the target tg as the frame
// has it drawn. The text under the target must contain want, as clickOn checks.
func wheelAt(t *testing.T, m Model, tg target, want string, up bool) Model {
	t.Helper()
	frame := m.render()
	ht, ok := frame.find(tg)
	if !ok {
		t.Fatalf("no target %+v to wheel over on screen:\n%s", tg, frame.String())
	}
	under := ansi.Strip(ansi.Cut(frame.lines[ht.y0], ht.x0, ht.x1))
	if !strings.Contains(under, want) {
		t.Fatalf("target %+v is drawn over %q, want %q", tg, under, want)
	}
	button := tea.MouseWheelDown
	if up {
		button = tea.MouseWheelUp
	}
	return send(t, m, tea.MouseWheelMsg(tea.Mouse{X: ht.x0, Y: ht.y0, Button: button}))
}

// wheelAtCell turns the wheel over cell (x, y), and returns the model.
func wheelAtCell(t *testing.T, m Model, x, y int, up bool) Model {
	t.Helper()
	button := tea.MouseWheelDown
	if up {
		button = tea.MouseWheelUp
	}
	return send(t, m, tea.MouseWheelMsg(tea.Mouse{X: x, Y: y, Button: button}))
}

func TestWheelOverTheListMovesTheCursorOneVM(t *testing.T) {
	_, m := sizedWith(t, 100, 30, twoVMs)
	m = send(t, m, refreshed{vms: mustList(t, m)})

	m = wheelAt(t, m, target{kind: "vm", index: 1}, "beta", false)
	if m.vmList.cursor != 1 || m.cur.Name != "beta" {
		t.Fatalf("wheel down should move to beta: cursor=%d cur=%q", m.vmList.cursor, m.cur.Name)
	}
	m = wheelAt(t, m, target{kind: "vm", index: 1}, "beta", false)
	if m.vmList.cursor != 1 {
		t.Errorf("wheel down past the last VM should stop, cursor=%d", m.vmList.cursor)
	}
	m = wheelAt(t, m, target{kind: "vm", index: 0}, "alpha", true)
	if m.vmList.cursor != 0 || m.cur.Name != "alpha" {
		t.Errorf("wheel up should move back to alpha: cursor=%d cur=%q", m.vmList.cursor, m.cur.Name)
	}
	if top := frameLines(m)[1]; !strings.Contains(top, "─ alpha ") {
		t.Errorf("the detail should follow the cursor, title row = %q", top)
	}
}

func TestWheelOverTheListOnAPhoneMovesTheCursor(t *testing.T) {
	_, m := sizedWith(t, 50, 40, twoVMs)
	m = send(t, m, refreshed{vms: mustList(t, m)})

	m = wheelAt(t, m, target{kind: "vm", index: 0}, "alpha", false)
	if m.focus != focusList || m.cur.Name != "beta" {
		t.Errorf("wheel on the phone list should move the cursor only: focus=%v cur=%q", m.focus, m.cur.Name)
	}
}

func TestWheelOverTheActivityScrollsItToOlderLines(t *testing.T) {
	_, m := sizedWith(t, 100, 26, func(env *fake.Env) {
		env.AddVM(fake.VM{Name: "alpha", State: "stopped", CPUs: 2, MemBytes: 4 << 30})
	})
	m = send(t, m, refreshed{vms: mustList(t, m)})
	var notes []string
	for i := 0; i < 30; i++ {
		notes = append(notes, fmt.Sprintf("note %02d", i))
	}
	m.setNotes("alpha", notes...)
	if view := m.View().Content; !strings.Contains(view, "note 29") {
		t.Fatalf("the newest note should show before any scroll:\n%s", view)
	}

	m = wheelAt(t, m, target{kind: "area", key: "activity"}, "activity", true)
	view := ansi.Strip(m.View().Content)
	if m.actOff != 1 || strings.Contains(view, "note 29") || !strings.Contains(view, "note 28") {
		t.Fatalf("one notch up should show the line before the newest: actOff=%d\n%s", m.actOff, view)
	}
	if !strings.Contains(view, "earlier, 1 newer") {
		t.Errorf("a scrolled log should count the newer lines below:\n%s", view)
	}

	for i := 0; i < 3; i++ {
		m = wheelAt(t, m, target{kind: "area", key: "activity"}, "activity", true)
	}
	view = ansi.Strip(m.View().Content)
	if !strings.Contains(view, "note 25") || strings.Contains(view, "note 26") {
		t.Errorf("four notches up should end on note 25:\n%s", view)
	}

	for i := 0; i < 10; i++ {
		m = wheelAt(t, m, target{kind: "area", key: "activity"}, "activity", false)
	}
	if m.actOff != 0 || !strings.Contains(ansi.Strip(m.View().Content), "note 29") {
		t.Errorf("wheel down past the newest should show the newest again: actOff=%d", m.actOff)
	}
}

func TestWheelUpStopsAtTheOldestLine(t *testing.T) {
	_, m := sizedWith(t, 100, 26, func(env *fake.Env) {
		env.AddVM(fake.VM{Name: "alpha", State: "stopped", CPUs: 2, MemBytes: 4 << 30})
	})
	m = send(t, m, refreshed{vms: mustList(t, m)})
	var notes []string
	for i := 0; i < 30; i++ {
		notes = append(notes, fmt.Sprintf("note %02d", i))
	}
	m.setNotes("alpha", notes...)

	for i := 0; i < 60; i++ {
		m = wheelAt(t, m, target{kind: "area", key: "activity"}, "activity", true)
	}
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "note 00") || strings.Contains(view, "earlier") {
		t.Errorf("the oldest line should show at the top, with no earlier count:\n%s", view)
	}
	if strings.Contains(view, "note 29") {
		t.Errorf("scrolled to the top, the newest line is out of view:\n%s", view)
	}
}

func TestNewNotesShowTheNewestAgain(t *testing.T) {
	_, m := sizedWith(t, 100, 26, func(env *fake.Env) {
		env.AddVM(fake.VM{Name: "alpha", State: "stopped", CPUs: 2, MemBytes: 4 << 30})
	})
	m = send(t, m, refreshed{vms: mustList(t, m)})
	var notes []string
	for i := 0; i < 30; i++ {
		notes = append(notes, fmt.Sprintf("note %02d", i))
	}
	m.setNotes("alpha", notes...)
	m = wheelAt(t, m, target{kind: "area", key: "activity"}, "activity", true)

	m.setNotes("alpha", "fresh")
	if m.actOff != 0 {
		t.Errorf("new notes should reset the scroll, actOff=%d", m.actOff)
	}
}

func TestWheelOverABlankAreaDoesNothing(t *testing.T) {
	_, m := sizedWith(t, 100, 30, twoVMs)
	m = send(t, m, refreshed{vms: mustList(t, m)})
	m = send(t, m, key("enter")) // alpha's actions, so the activity is drawn
	m = send(t, m, key("esc"))

	// The header row, and the list pane below its two rows, have no targets.
	before := m
	for _, c := range [][2]int{{0, 0}, {3, 0}, {3, 20}, {50, 0}} {
		if _, ok := m.render().hitAt(c[0], c[1]); ok {
			t.Fatalf("cell %v should have no target", c)
		}
		m = wheelAtCell(t, m, c[0], c[1], false)
		m = wheelAtCell(t, m, c[0], c[1], true)
	}
	if m.focus != before.focus || m.vmList.cursor != before.vmList.cursor || m.cur.Name != before.cur.Name || m.actOff != before.actOff || m.mode != before.mode {
		t.Errorf("the wheel over blank space changed the screen")
	}
}

func TestClickingTheActivityDoesNothing(t *testing.T) {
	_, m := sizedWith(t, 100, 30, twoVMs)
	m = send(t, m, refreshed{vms: mustList(t, m)})
	m = send(t, m, key("enter")) // alpha's actions
	m = clickOn(t, m, target{kind: "area", key: "activity"}, "activity")
	if m.mode != dActions || m.cur.Name != "alpha" || m.focus != focusDetail {
		t.Errorf("a click on the activity should do nothing: mode=%v cur=%q focus=%v", m.mode, m.cur.Name, m.focus)
	}
}

func TestWheelIsIgnoredDuringAPromptExceptOverItsOptions(t *testing.T) {
	_, m := sizedWith(t, 100, 30, twoVMs)
	m = send(t, m, refreshed{vms: mustList(t, m)})
	m = send(t, m, key("enter")) // alpha's actions
	m = send(t, m, key("down"))  // Restart
	m = send(t, m, key("enter")) // Restart's profile step
	if m.mode != dPrompt || m.ch.step != "Profile" {
		t.Fatalf("expected the profile step, mode=%v step=%q", m.mode, m.ch.step)
	}

	// The list is drawn beside the prompt but takes no wheel.
	m = wheelAt(t, m, target{kind: "vm", index: 1}, "beta", false)
	if m.cur.Name != "alpha" || m.vmList.cursor != 0 {
		t.Errorf("the wheel over the list during a prompt should do nothing: cur=%q", m.cur.Name)
	}

	// alpha's size is the small profile, which is preselected.
	if m.ch.list.cursor != 0 {
		t.Fatalf("the small profile should be preselected, cursor=%d", m.ch.list.cursor)
	}
	m = wheelAt(t, m, target{kind: "opt", index: 1}, "medium", false)
	if m.ch.list.cursor != 1 {
		t.Errorf("wheel down over the options should move the option cursor, cursor=%d", m.ch.list.cursor)
	}
	m = wheelAt(t, m, target{kind: "opt", index: 0}, "small", true)
	if m.ch.list.cursor != 0 {
		t.Errorf("wheel up should move the option cursor back, cursor=%d", m.ch.list.cursor)
	}
	if m.mode != dPrompt {
		t.Errorf("the wheel should not choose an option, mode=%v", m.mode)
	}
}

func TestWheelOverAYesNoPromptMovesBetweenTheButtons(t *testing.T) {
	_, m := sizedWith(t, 100, 30, func(env *fake.Env) {
		env.AddVM(fake.VM{Name: "alpha", State: "running", CPUs: 2, MemBytes: 4 << 30})
		env.HoldImage("alpha")
	})
	m = send(t, m, refreshed{vms: mustList(t, m)})
	m = send(t, m, key("enter")) // alpha's actions
	m = send(t, m, key("enter")) // Stop: the confirm, Yes preselected

	m = wheelAt(t, m, target{kind: "opt", index: 1}, "No", false)
	if m.ch.list.cursor != 1 {
		t.Errorf("wheel down should move to No, cursor=%d", m.ch.list.cursor)
	}
}

func TestWheelIsIgnoredWhileAnOperationRuns(t *testing.T) {
	_, m := sizedWith(t, 100, 30, twoVMs)
	m = send(t, m, refreshed{vms: mustList(t, m)})
	m = send(t, m, key("enter")) // alpha
	m, _ = m.busy("Stopping alpha...", "stopped", func(*manager.Manager) error { return nil })
	if m.mode != dBusy {
		t.Fatalf("expected the busy screen, mode=%v", m.mode)
	}
	m = wheelAt(t, m, target{kind: "vm", index: 1}, "beta", false)
	if m.cur.Name != "alpha" || m.vmList.cursor != 0 || m.mode != dBusy {
		t.Errorf("the wheel during an operation should do nothing: cur=%q mode=%v", m.cur.Name, m.mode)
	}
}
