package ui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// View renders the frame and turns on mouse clicks.
func (m Model) View() tea.View {
	frame := m.render()
	v := tea.NewView(frame.String())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	return v
}

// size is the frame size: the terminal, but never below the minimum.
func (m Model) size() (int, int) {
	w, h := m.termW, m.termH
	if w == 0 {
		w = 80
	}
	if h == 0 {
		h = 24
	}
	if w < minW {
		w = minW
	}
	if h < minH {
		h = minH
	}
	return w, h
}

// wide reports whether the frame is wide enough for the list and the detail side by side.
func (m Model) wide() bool {
	w, _ := m.size()
	return w >= phoneBreak
}

// listWidth is the VM list's width on a wide terminal: a third of the frame,
// from 28 to 40 columns.
func listWidth(w int) int {
	return min(max(w/3, 28), 40)
}

// render builds the frame: header, body and keybar. View and click handling
// both use it, so every click target is where it is drawn. It also pins each
// list's scroll offset to what is drawn, so the lists keep their place. That is
// why it takes a pointer.
func (m *Model) render() Block {
	w, h := m.size()
	bodyH := h - 2 // the header and the keybar
	var body Block
	switch {
	case w >= phoneBreak:
		lw := listWidth(w)
		body = hstack(m.listPane(lw, bodyH), m.detailPane(w-lw, bodyH))
	case m.focus == focusDetail:
		body = m.detailPane(w, bodyH)
	default:
		body = m.listPane(w, bodyH)
	}
	return fit(vstack(m.headerBar(w), body, m.keyBar(w)), w, h)
}

// totals sums the running VMs' configured sizes.
func (m Model) totals() (running, cpus int, mem uint64) {
	for _, v := range m.vms {
		if v.State == "running" {
			running++
			cpus += v.CPUs
			mem += v.MemBytes
		}
	}
	return
}

// headerBar is the top row: the brand, then the running VMs' vCPU and memory
// against the host's totals. On a wide terminal they are gauges; on a phone they
// are a count and the sizes.
func (m Model) headerBar(w int) Block {
	running, cpus, mem := m.totals()
	left := paint("◆ tartui", theme.Brand, nil, true)
	var right string
	if w < phoneBreak {
		right = paint(fmt.Sprintf("%d/%d", running, len(m.vms)), theme.Good, nil, false) +
			paint(" ▸ ", theme.Faint, nil, false) +
			paint(fmt.Sprintf("%dc %sG", cpus, gibShort(mem)), theme.Dim, nil, false)
	} else {
		cpuTotal, memTotal := "?", "?"
		if m.hostCPUs > 0 {
			cpuTotal = fmt.Sprint(m.hostCPUs)
		}
		if m.hostMem > 0 {
			memTotal = gibShort(m.hostMem) + "G"
		}
		right = paint("vCPU ", theme.Dim, nil, false) +
			gauge(float64(cpus), float64(m.hostCPUs), 8) +
			paint(fmt.Sprintf(" %d/%s", cpus, cpuTotal), theme.Text, nil, false) +
			"   " + paint("mem ", theme.Dim, nil, false) +
			gauge(gibf(mem), gibf(m.hostMem), 8) +
			paint(fmt.Sprintf(" %s/%s", gibShort(mem), memTotal), theme.Text, nil, false)
	}
	gap := max(w-ansi.StringWidth(left)-ansi.StringWidth(right), 1)
	return textBlock([]string{left + strings.Repeat(" ", gap) + right}, w)
}

// hint is one keybar entry: a key glyph and its label. press is the key that a
// click on the entry presses, or "" when the entry is only a reminder.
type hint struct{ glyph, label, press string }

// block draws the entry: a click target when it presses a key.
func (h hint) block() Block {
	s := paint(h.glyph, theme.Focus, nil, true)
	if h.label != "" {
		s += " " + paint(h.label, theme.Dim, nil, false)
	}
	if h.press == "" {
		return textBlock([]string{s}, ansi.StringWidth(s))
	}
	return hitBlock(s, target{kind: "key", key: h.press})
}

// backHint is the way back one step: esc, shown as the back button on a phone.
func (m Model) backHint() hint {
	if m.wide() {
		return hint{"esc", "back", "esc"}
	}
	return hint{"‹", "back", "esc"}
}

// hints are the keybar's entries for what is on screen, most important first:
// when the keybar is short, the last ones go. A phone leaves out the move hints,
// which are reminders rather than taps, and leads with the back button.
func (m Model) hints() []hint {
	wide := m.wide()
	move := hint{"↑↓", "move", ""}
	switch {
	case m.focus == focusList:
		hs := []hint{{"⏎", "open", "enter"}}
		if wide {
			hs = append([]hint{move}, hs...)
			hs = append(hs, hint{"tab", "focus", "tab"})
		}
		return append(hs, hint{"r", "refresh", "r"}, hint{"q", "quit", "q"})
	case m.mode == dPrompt:
		if m.ch.yesNo() {
			move.glyph = "←→"
		}
		enter := hint{"⏎", "choose", "enter"}
		if !wide {
			return []hint{m.backHint(), enter}
		}
		return []hint{move, enter, m.backHint()}
	case m.mode == dBusy:
		if m.op == nil {
			return []hint{{"esc", "cancel", "esc"}}
		}
		// Not a tap: a stray tap must not quit an operation that is running.
		return []hint{{"ctrl+c", "quit", ""}}
	}
	enter := hint{"⏎", "run", "enter"}
	if !wide {
		return []hint{m.backHint(), enter, {"r", "refresh", "r"}, {"q", "quit", "q"}}
	}
	move.glyph = "←→"
	return []hint{move, enter, {"tab", "list", "tab"}, m.backHint(), {"r", "refresh", "r"}, {"q", "quit", "q"}}
}

// keyRight is the keybar's right side: the toast while it lasts, else the
// refresh in progress or the time since the last read of the VMs.
func (m Model) keyRight() string {
	if m.toast.text != "" {
		return paint(m.toast.text, m.toast.color, nil, false)
	}
	if m.inflight && m.mode != dBusy {
		return paint(m.spin.View(), theme.Brand, nil, false) + paint(" updating", theme.Dim, nil, false)
	}
	if m.lastRefresh.IsZero() {
		return ""
	}
	secs := max(0, int(m.now().Sub(m.lastRefresh).Seconds()))
	return paint(fmt.Sprintf("updated %ds ago", secs), theme.Dim, nil, false)
}

// keyRightMin is the fewest cells the keybar's right side is worth cutting to:
// less than that and it is left out.
const keyRightMin = 8

// keyBar is the keybar: the hints for the screen on the left, and the toast or
// the refresh time on the right. The hints come first and keep their place, so
// the right side gets only the room they leave. It is cut with … when a little
// short, and left out when too little is left to read.
func (m Model) keyBar(w int) Block {
	parts := []Block{blank(1, 1)} // one column of margin on the left
	used := 1
	for i, hn := range m.hints() {
		b := hn.block()
		gap := 0
		if i > 0 {
			gap = 2
		}
		if used+gap+b.w > w {
			break
		}
		if gap > 0 {
			parts = append(parts, blank(gap, 1))
		}
		parts = append(parts, b)
		used += gap + b.w
	}
	left := hstack(parts...)
	right := m.keyRight()
	room := w - left.w - 1 // at least one column between the hints and the right side
	rw := ansi.StringWidth(right)
	switch {
	case rw == 0 || rw <= room:
	case room >= keyRightMin:
		right = ansi.Truncate(right, room, "…") + ansi.ResetStyle
		rw = room
	default:
		right = ""
	}
	if right == "" {
		return fit(left, w, 1)
	}
	gap := w - left.w - rw
	return fit(hstack(left, blank(gap, 1), textBlock([]string{right}, rw)), w, 1)
}
