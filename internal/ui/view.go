package ui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"tartui/internal/manager"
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

// render builds the frame: header, body and keybar. View and click handling
// both use it, so every click target is where it is drawn. It also pins each
// list's scroll offset to what is drawn, so the lists keep their place. That is
// why it takes a pointer.
func (m *Model) render() Block {
	w, h := m.size()
	bodyH := h - 2
	// The list screen has a status line above the keybar.
	list := m.screen == scrList
	if list {
		bodyH--
	}

	var body Block
	if w < phoneBreak {
		body = m.mainPane(w, bodyH)
	} else {
		body = hstack(m.statusPane(sideW, bodyH), m.mainPane(w-sideW, bodyH))
	}
	parts := []Block{m.headerBar(w), body}
	if list {
		parts = append(parts, m.statusBar(w))
	}
	parts = append(parts, m.footerBar(w))
	return fit(vstack(parts...), w, h)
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

// headerBar is the top row: the brand, then the VM counts and totals.
func (m Model) headerBar(w int) Block {
	running, cpus, mem := m.totals()
	sep := paint("  ·  ", theme.Faint, nil, false)
	left := pill("tartui", theme.Brand)
	var right string
	if w < phoneBreak {
		right = paint(fmt.Sprintf("%d/%d running", running, len(m.vms)), theme.Good, nil, false) + sep +
			paint(fmt.Sprintf("%d vCPU · %s", cpus, gibText(mem)), theme.Dim, nil, false)
	} else {
		right = paint(fmt.Sprintf("%d VMs", len(m.vms)), theme.Sub, nil, false) + sep +
			paint(fmt.Sprintf("%d running", running), theme.Good, nil, false) + sep +
			paint(fmt.Sprintf("host %s CPU · %s",
				manager.CPUTotal(m.hostCPUs), manager.MemTotal(m.hostMem)), theme.Dim, nil, false)
	}
	gap := max(w-lipgloss.Width(left)-lipgloss.Width(right), 1)
	return textBlock([]string{left + strings.Repeat(" ", gap) + right}, w)
}
