package ui

import (
	tea "charm.land/bubbletea/v2"
)

// handleKey routes a key to the list or the detail, by focus and mode.
// Ctrl+C quits from anywhere.
func (m Model) handleKey(k string) (Model, tea.Cmd) {
	if k == "ctrl+c" {
		return m, tea.Quit
	}
	if m.focus == focusList {
		return m.keyList(k)
	}
	switch m.mode {
	case dPrompt:
		return m.keyPrompt(k)
	case dBusy:
		return m.keyBusy(k)
	}
	return m.keyActions(k)
}

// press handles a click on a target. A click on a VM row selects it on a wide
// terminal and opens it on a phone. A click on an action runs it, and a click on
// an option chooses it, as enter would. A click on a key presses that key.
func (m Model) press(t target) (Model, tea.Cmd) {
	switch t.kind {
	case "vm":
		// The list does not take clicks while a prompt or an operation is up.
		if m.mode != dActions || t.index >= len(m.vms) {
			return m, nil
		}
		m.selectVM(t.index)
		if !m.wide() {
			return m.handleKey("enter")
		}
		return m, nil
	case "action":
		m.actCursor = t.index
		m.focus = focusDetail
		return m.handleKey("enter")
	case "opt":
		m.ch.list.cursor = t.index
		return m.handleKey("enter")
	case "area":
		return m, nil // a scroll area: a click on it does nothing
	}
	return m.handleKey(t.key)
}

// wheel handles one notch of the mouse wheel, dir -1 for up and 1 for down, at
// cell (x, y). Over a VM row it moves the list cursor, one VM. Over the activity
// log it scrolls the log, one line, up to older lines. Over a prompt's option it
// moves the option cursor. Anywhere else it does nothing. The list and the log
// take the wheel only when no prompt or operation is up; the options take it
// during a prompt.
func (m Model) wheel(x, y, dir int) (Model, tea.Cmd) {
	t, ok := m.render().hitAt(x, y)
	if !ok {
		return m, nil
	}
	switch {
	case t.kind == "opt" && m.mode == dPrompt:
		m.ch.list.cursor = min(max(m.ch.list.cursor+dir, 0), len(m.ch.opts)-1)
	case t.kind == "vm" && m.mode == dActions:
		if dir < 0 {
			return m.keyList("up")
		}
		return m.keyList("down")
	case t.kind == "area" && t.key == "activity" && m.mode == dActions:
		m.actOff = max(m.actOff-dir, 0) // the render keeps it within the log
	}
	return m, nil
}

// keyList is the VM list's keys. On a wide terminal the detail follows the
// cursor; enter, tab or → moves focus to the detail. On a phone enter opens it.
func (m Model) keyList(k string) (Model, tea.Cmd) {
	switch k {
	case "up", "k":
		if m.vmList.cursor > 0 {
			m.selectVM(m.vmList.cursor - 1)
		}
	case "down", "j":
		if m.vmList.cursor < len(m.vms)-1 {
			m.selectVM(m.vmList.cursor + 1)
		}
	case "enter":
		if len(m.vms) == 0 {
			return m, nil
		}
		m.focus = focusDetail
		return m.refreshNow()
	case "tab", "right":
		if m.wide() && len(m.vms) > 0 {
			m.focus = focusDetail
		}
	case "r":
		return m.refreshNow()
	case "q":
		return m, tea.Quit
	}
	return m, nil
}

// keyActions is the action bar's keys. ←/→ and ↑/↓ move along it, enter runs
// the selected action, esc goes back to the list, and tab moves to the list on
// a wide terminal.
func (m Model) keyActions(k string) (Model, tea.Cmd) {
	switch k {
	case "up", "k", "left", "h":
		m.actCursor = max(m.actCursor-1, 0)
	case "down", "j", "right", "l":
		if m.actCursor < len(m.actions)-1 {
			m.actCursor++
		}
	case "esc":
		m.focus = focusList
		m.setNotes(m.cur.Name)
		return m.refreshNow()
	case "tab":
		if m.wide() {
			m.focus = focusList
		}
	case "enter":
		if m.cur.Name == "" || len(m.actions) == 0 {
			return m, nil
		}
		m.setNotes(m.cur.Name)
		return m.act(m.actions[m.actCursor])
	case "r":
		return m.refreshNow()
	case "q":
		return m, tea.Quit
	}
	return m, nil
}

// keyPrompt is a prompt's keys. Esc goes back one step; q and r wait until the
// prompt is answered or left.
func (m Model) keyPrompt(k string) (Model, tea.Cmd) {
	n := len(m.ch.opts)
	switch k {
	case "up", "k", "left", "h":
		if m.ch.list.cursor > 0 {
			m.ch.list.cursor--
		}
	case "down", "j", "right", "l":
		if m.ch.list.cursor < n-1 {
			m.ch.list.cursor++
		}
	case "esc":
		return m.back()
	case "enter":
		return m.ch.next(m, m.ch.opts[m.ch.list.cursor].value)
	}
	return m, nil
}

// keyBusy handles keys while a lookup or an operation runs. Esc cancels a
// lookup, and the flow's result is then dropped. An operation cannot be
// cancelled, so its keys are ignored.
func (m Model) keyBusy(k string) (Model, tea.Cmd) {
	if k == "esc" && m.op == nil {
		m.seq++
		m.queue = nil
		return m.toActions()
	}
	return m, nil
}
