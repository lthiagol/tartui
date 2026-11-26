package ui

import (
	tea "charm.land/bubbletea/v2"
)

// handleKey routes a key to the handler of the current screen.
func (m Model) handleKey(k string) (Model, tea.Cmd) {
	if k == "ctrl+c" {
		return m, tea.Quit
	}
	switch m.screen {
	case scrList:
		return m.keyList(k)
	case scrActions:
		return m.keyActions(k)
	case scrChoose:
		return m.keyChoose(k)
	case scrBusy:
		return m.keyBusy(k)
	}
	return m, nil
}

// press handles a click on a target. A click on a row moves that list's cursor
// to the row and then presses enter, as the keyboard would. A click on a key
// presses that key.
func (m Model) press(t target) (Model, tea.Cmd) {
	switch t.kind {
	case "vm":
		m.vmList.cursor = t.index
	case "action":
		m.actList.cursor = t.index
	case "opt":
		m.ch.list.cursor = t.index
	default:
		return m.handleKey(t.key)
	}
	return m.handleKey("enter")
}

func (m Model) keyList(k string) (Model, tea.Cmd) {
	switch k {
	case "up", "k":
		if m.vmList.cursor > 0 {
			m.vmList.cursor--
			return m, nil
		}
	case "down", "j":
		if m.vmList.cursor < len(m.vms)-1 {
			m.vmList.cursor++
			return m, nil
		}
	case "enter":
		if len(m.vms) == 0 {
			return m, nil
		}
		m.cur = m.vms[m.vmList.cursor]
		m.setNotes(m.cur.Name)
		m.actList = listView{}
		m.actions = actionsFor(m.cur.State)
		m.screen = scrActions
		return m.refreshNow()
	case "r":
		return m.refreshNow()
	case "q":
		return m, tea.Quit
	}
	return m, nil
}

func (m Model) keyActions(k string) (Model, tea.Cmd) {
	switch k {
	case "up", "k":
		if m.actList.cursor > 0 {
			m.actList.cursor--
		}
	case "down", "j":
		if m.actList.cursor < len(m.actions)-1 {
			m.actList.cursor++
		}
	case "esc":
		m.screen = scrList
		m.setNotes(m.cur.Name)
		return m.refreshNow()
	case "r":
		return m.refreshNow()
	case "q":
		return m, tea.Quit
	case "enter":
		m.setNotes(m.cur.Name)
		return m.act(m.actions[m.actList.cursor])
	}
	return m, nil
}

func (m Model) keyChoose(k string) (Model, tea.Cmd) {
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
		m.warns = nil
		m.screen = m.ch.back
		return m, nil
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
