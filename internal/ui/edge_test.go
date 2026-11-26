package ui

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"tartui/internal/fake"
)

// emptyFrame checks a frame of m: it is exactly the terminal's size, no line is
// wider, and every click target lies inside it.
func emptyFrame(t *testing.T, m Model, name string) {
	t.Helper()
	w, h := m.size()
	lines := strings.Split(m.View().Content, "\n")
	if len(lines) != h {
		t.Errorf("%s: frame is %d lines, want %d", name, len(lines), h)
	}
	for i, l := range lines {
		if lw := lipgloss.Width(l); lw > w {
			t.Errorf("%s: line %d is %d cells wide, want <= %d: %q", name, i, lw, w, l)
		}
	}
	for _, ht := range m.render().hits {
		if ht.x0 < 0 || ht.y0 < 0 || ht.x1 > w || ht.y1 > h {
			t.Errorf("%s: target %+v lies outside the frame", name, ht)
		}
	}
}

// listText is the VM list's pane as text, so text from the detail beside it
// does not run into the phrase being looked for.
func listText(m Model) string {
	w, h := m.size()
	if w >= phoneBreak {
		w = listWidth(w)
	}
	return flat(m.listPane(w, h-2).String())
}

// sizes are the terminals the edge cases are drawn at: the phone minimum, a
// phone, and a wide terminal.
var edgeSizes = [][2]int{{40, 16}, {50, 20}, {100, 30}}

func TestEmptyListShowsTheHintAndNoActions(t *testing.T) {
	for _, sz := range edgeSizes {
		_, m := sized(t, sz[0], sz[1])
		m = send(t, m, refreshed{vms: mustList(t, m)})
		name := fmt.Sprintf("%dx%d empty", sz[0], sz[1])

		if text := listText(m); !strings.Contains(text, "No Tart VMs yet — create one with tart clone") {
			t.Errorf("%s: the list should say there are no VMs yet:\n%s", name, m.View().Content)
		}
		if m.cur.Name != "" || len(m.actions) != 0 {
			t.Errorf("%s: no VM should mean no actions: cur=%q actions=%v", name, m.cur.Name, m.actions)
		}
		if w := sz[0]; w >= phoneBreak {
			if text := flat(m.View().Content); !strings.Contains(text, "Create a VM with tart clone, then press r.") {
				t.Errorf("%s: the detail should give a hint:\n%s", name, m.View().Content)
			}
		}
		emptyFrame(t, m, name)
	}
}

// TestEmptyListKeysAndClicksDoNothing presses every key the picker takes, and
// clicks and wheels over the frame, with no VM. Nothing may panic, and the
// screen stays the list.
func TestEmptyListKeysAndClicksDoNothing(t *testing.T) {
	keys := []string{"enter", "esc", "up", "down", "left", "right", "tab", "k", "j", "h", "l", "r", "x"}
	for _, sz := range edgeSizes {
		for _, detail := range []bool{false, true} {
			_, m := sized(t, sz[0], sz[1])
			m = send(t, m, refreshed{vms: mustList(t, m)})
			if detail {
				m.focus = focusDetail // a detail with no VM, if a VM went away under it
			}
			for _, k := range keys {
				m = send(t, m, key(k))
			}
			w, h := m.size()
			for y := 0; y < h; y += 2 {
				for x := 0; x < w; x += 2 { // every other cell, to keep the test quick
					m = click(t, m, x, y)
				}
			}
			m = send(t, m, tea.MouseWheelMsg(tea.Mouse{X: 3, Y: 3, Button: tea.MouseWheelDown}))
			m = send(t, m, tea.MouseWheelMsg(tea.Mouse{X: 3, Y: 3, Button: tea.MouseWheelUp}))
			if len(m.actions) != 0 || m.cur.Name != "" {
				t.Errorf("%dx%d detail=%v: keys made a VM current: cur=%q actions=%v", sz[0], sz[1], detail, m.cur.Name, m.actions)
			}
			emptyFrame(t, m, fmt.Sprintf("%dx%d keys", sz[0], sz[1]))
		}
	}
}

// TestListErrorWithNoVMsShowsTheBanner: a failed read with nothing known is an
// error, not an empty list, so the empty-state hint does not show.
func TestListErrorWithNoVMsShowsTheBanner(t *testing.T) {
	for _, sz := range edgeSizes {
		_, m := sized(t, sz[0], sz[1])
		m = send(t, m, refreshed{err: errors.New("tart is busy")})
		text := flat(m.View().Content)
		name := fmt.Sprintf("%dx%d error, no VMs", sz[0], sz[1])
		if !strings.Contains(text, "tart list failed: tart is busy") {
			t.Errorf("%s: the error banner is missing:\n%s", name, m.View().Content)
		}
		if strings.Contains(text, "No Tart VMs yet") {
			t.Errorf("%s: a failed read must not claim there are no VMs:\n%s", name, m.View().Content)
		}
		emptyFrame(t, m, name)
	}
}

// TestListErrorKeepsTheLastKnownVMs: a failed read keeps the list it had, with
// the banner above it, until a read works again.
func TestListErrorKeepsTheLastKnownVMs(t *testing.T) {
	for _, sz := range edgeSizes {
		env, m := sizedWith(t, sz[0], sz[1], func(env *fake.Env) {
			env.AddVM(fake.VM{Name: "alpha", State: "stopped", CPUs: 2, MemBytes: 4 << 30})
		})
		m = send(t, m, refreshed{vms: mustList(t, m)})
		name := fmt.Sprintf("%dx%d stale", sz[0], sz[1])

		m = send(t, m, refreshed{err: errors.New("tart is busy")})
		text := flat(m.View().Content)
		if !strings.Contains(text, "tart list failed: tart is busy") {
			t.Errorf("%s: the error banner is missing:\n%s", name, m.View().Content)
		}
		if !strings.Contains(text, "alpha") {
			t.Errorf("%s: the last known VM should stay in the list:\n%s", name, m.View().Content)
		}
		emptyFrame(t, m, name)

		delete(env.VMs, "alpha")
		m = send(t, m, refreshed{vms: mustList(t, m)})
		if strings.Contains(flat(m.View().Content), "tart list failed") {
			t.Errorf("%s: the banner should clear once a read works", name)
		}
	}
}

func TestUnknownVMSizeShowsADashAndSizeUnknown(t *testing.T) {
	env, m := sizedWith(t, 100, 30, func(env *fake.Env) {
		env.AddVM(fake.VM{Name: "alpha", State: "stopped"})
		env.AddVM(fake.VM{Name: "beta", State: "stopped", CPUs: 2, MemBytes: 4 << 30})
	})
	_ = env
	m = send(t, m, refreshed{vms: mustList(t, m)})

	if row := ansi.Strip(m.vmRow(0, 24)); !strings.Contains(row, "   -     -") {
		t.Errorf("an unknown size should show - in the list: %q", row)
	}
	if row := ansi.Strip(m.vmRow(1, 24)); !strings.Contains(row, "2c") {
		t.Errorf("a known size should still show its vCPUs: %q", row)
	}

	m = clickOn(t, m, target{kind: "vm", index: 0}, "alpha")
	if !strings.Contains(flat(m.View().Content), "size unknown") {
		t.Errorf("the spec line should say the size is unknown:\n%s", m.View().Content)
	}
	emptyFrame(t, m, "unknown size")
}

func TestLongVMNamesAreTruncated(t *testing.T) {
	long := "machine-with-a-very-long-name-that-goes-on-and-on-and-on"
	for _, sz := range edgeSizes {
		_, m := sizedWith(t, sz[0], sz[1], func(env *fake.Env) {
			env.AddVM(fake.VM{Name: long, State: "stopped", CPUs: 2, MemBytes: 4 << 30})
		})
		m = send(t, m, refreshed{vms: mustList(t, m)})
		name := fmt.Sprintf("%dx%d long name", sz[0], sz[1])

		view := m.View().Content
		if strings.Contains(view, long) {
			t.Errorf("%s: the full name should not fit and must be cut:\n%s", name, view)
		}
		if !strings.Contains(view, "…") {
			t.Errorf("%s: a cut name should end with …:\n%s", name, view)
		}
		if w := sz[0]; w >= phoneBreak {
			// The detail's title is the name, cut to the top border.
			if top := frameLines(m)[1]; !strings.Contains(top, "…") {
				t.Errorf("%s: the detail title should be cut with …, row = %q", name, top)
			}
		}
		emptyFrame(t, m, name)
	}
}

// TestKeybarKeepsQuitAndBackAtPhoneWidths: the keybar's hints come first, so the
// quit hint stays on a phone list, and the back button in the actions and prompts.
func TestKeybarKeepsQuitAndBackAtPhoneWidths(t *testing.T) {
	for _, sz := range [][2]int{{40, 16}, {50, 20}} {
		_, m := sizedWith(t, sz[0], sz[1], twoVMs)
		m = send(t, m, refreshed{vms: mustList(t, m)})
		name := fmt.Sprintf("%dx%d", sz[0], sz[1])

		keys := frameLines(m)[sz[1]-1]
		for _, want := range []string{"⏎ open", "r refresh", "q quit"} {
			if !strings.Contains(keys, want) {
				t.Errorf("%s list keybar %q misses %q", name, keys, want)
			}
		}

		m = send(t, m, key("enter")) // alpha
		keys = frameLines(m)[sz[1]-1]
		for _, want := range []string{"‹ back", "⏎ run", "r refresh", "q quit"} {
			if !strings.Contains(keys, want) {
				t.Errorf("%s actions keybar %q misses %q", name, keys, want)
			}
		}
	}
}

// TestEveryEdgeScreenFitsTheFrame draws the edge-case screens at the phone
// minimum and at 50x20.
func TestEveryEdgeScreenFitsTheFrame(t *testing.T) {
	for _, sz := range [][2]int{{40, 16}, {50, 20}} {
		w, h := sz[0], sz[1]
		_, m := sizedWith(t, w, h, func(env *fake.Env) {
			env.AddVM(fake.VM{Name: "unknown-size-vm-with-a-long-name", State: "running"})
			env.HoldImage("unknown-size-vm-with-a-long-name")
		})
		m = send(t, m, refreshed{vms: mustList(t, m)})
		m = send(t, m, key("enter")) // the actions of a running VM with unknown size
		m = send(t, m, refreshed{err: errors.New("tart is busy")})
		emptyFrame(t, m, fmt.Sprintf("%dx%d error and unknown size", w, h))
		m = send(t, m, key("enter")) // Stop: the confirm
		emptyFrame(t, m, fmt.Sprintf("%dx%d confirm", w, h))
	}
}

// TestScrolledLogFitsTheFrameAtTheMinimum: a log the wheel has scrolled, at
// 40x16, keeps the frame's size and its markers.
func TestScrolledLogFitsTheFrameAtTheMinimum(t *testing.T) {
	_, m := sizedWith(t, 40, 16, func(env *fake.Env) {
		env.AddVM(fake.VM{Name: "alpha", State: "stopped", CPUs: 2, MemBytes: 4 << 30})
	})
	m = send(t, m, refreshed{vms: mustList(t, m)})
	m = send(t, m, key("enter")) // alpha's card
	var notes []string
	for i := 0; i < 30; i++ {
		notes = append(notes, fmt.Sprintf("note %02d", i))
	}
	m.setNotes("alpha", notes...)
	emptyFrame(t, m, "40x16 log")

	for i := 0; i < 5; i++ {
		m = wheelAt(t, m, target{kind: "area", key: "activity"}, "activity", true)
	}
	emptyFrame(t, m, "40x16 scrolled log")
	if view := flat(m.View().Content); !strings.Contains(view, "earlier,") || !strings.Contains(view, "newer") {
		t.Errorf("a scrolled log should count the lines above and below:\n%s", m.View().Content)
	}
}
