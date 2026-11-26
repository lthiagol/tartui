// Package ui is the Bubble Tea front end. Wide terminals (80 columns and up)
// show a status sidebar on the left and the main pane beside it. Narrower ones
// show the main pane alone, one column of tap targets, with the totals in the
// header.
//
// The main pane holds the VM list, the action menu, a prompt or a spinner.
// Every multi-step action is a chain of prompts. Each prompt hands its choice
// to a step function that either asks the next prompt or runs the work in the
// background.
//
// Files: model.go holds the state and the message loop, flow.go the actions
// and their prompts, keys.go the key and click routing, view.go the frame,
// components.go the parts of the frame, block.go the layout primitive that
// carries click targets, and theme.go every colour.
package ui

import (
	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"

	"tartui/internal/manager"
)

type screen int

const (
	scrList screen = iota
	scrActions
	scrChoose
	scrBusy
)

// Menu labels.
const (
	actStart     = "Start"
	actRestart   = "Restart"
	actStop      = "Stop"
	actSuspend   = "Suspend"
	actUnsuspend = "Unsuspend"
	actKill      = "Force kill"
	actRefresh   = "Refresh"
	actBack      = "Back"
)

// Values offered by the mode and confirm prompts.
const (
	modeHeadless = "headless"
	modeWindow   = "window"
	yes          = "yes"
	no           = "no"
)

// Layout. The frame is the terminal size, and every pane has a set size, so the
// screen does not change between views. Below phoneBreak columns the status
// sidebar goes away and the VM list is one column of tap targets.
const (
	minW       = 40 // phone-sized terminals work down to this width
	minH       = 16
	phoneBreak = 80 // narrower than this: one column, tap-friendly
	sideW      = 30 // status sidebar on wide terminals
)

// option is one row of a prompt: label shown, value passed to the step.
type option struct{ label, value string }

// step receives the chosen value and returns the next screen and command.
type step func(m Model, value string) (Model, tea.Cmd)

type prompt struct {
	title string
	opts  []option
	list  listView
	back  screen
	next  step
}

// yesNo is a two-option confirm, drawn as two buttons.
func (p prompt) yesNo() bool {
	return len(p.opts) == 2 && p.opts[0].value == yes
}

type refreshed struct {
	vms []manager.VMInfo
	err error
}

type opDone struct {
	notes []string
	err   error
}

// Model is the whole UI state.
type Model struct {
	mgr *manager.Manager

	termW, termH int
	screen       screen

	vms     []manager.VMInfo
	listErr error
	vmList  listView // the VM list; the cursor is also the VM the actions work on

	cur     manager.VMInfo
	actions []string
	actList listView
	notes   []string

	ch        prompt
	spin      spinner.Model
	busyTitle string
}

// New returns the UI for a manager.
func New(mgr *manager.Manager) Model {
	return Model{
		mgr:  mgr,
		spin: spinner.New(spinner.WithSpinner(spinner.Dot)),
	}
}

// Init loads the VM list.
func (m Model) Init() tea.Cmd {
	return m.refreshCmd()
}

// refreshCmd lists the VMs.
func (m Model) refreshCmd() tea.Cmd {
	mgr := m.mgr
	return func() tea.Msg {
		vms, err := mgr.List()
		return refreshed{vms: vms, err: err}
	}
}

func (m Model) selectedName() string {
	if m.vmList.cursor < len(m.vms) {
		return m.vms[m.vmList.cursor].Name
	}
	return ""
}

// busy runs fn in the background behind a spinner, then returns to the actions menu.
func (m Model) busy(title string, fn func(mg *manager.Manager) error) (Model, tea.Cmd) {
	mgr := m.mgr
	m.screen = scrBusy
	m.busyTitle = title
	run := func() tea.Msg {
		var notes []string
		mg := *mgr
		mg.Say = func(s string) { notes = append(notes, s) }
		return opDone{notes: notes, err: fn(&mg)}
	}
	return m, tea.Batch(m.spin.Tick, run)
}

// choose shows a prompt. Esc returns to back.
func (m Model) choose(title string, opts []option, cursor int, back screen, next step) (Model, tea.Cmd) {
	m.ch = prompt{title: title, opts: opts, list: listView{cursor: cursor}, back: back, next: next}
	m.screen = scrChoose
	return m, nil
}

// confirm asks yes/no. Only "Yes" runs next; anything else returns to the actions menu.
func (m Model) confirm(title string, defaultYes bool, next func(m Model) (Model, tea.Cmd)) (Model, tea.Cmd) {
	cursor := 0
	if !defaultYes {
		cursor = 1
	}
	return m.choose(title, []option{{"Yes", yes}, {"No", no}}, cursor, scrActions,
		func(m Model, v string) (Model, tea.Cmd) {
			if v == yes {
				return next(m)
			}
			return m.toActions()
		})
}

func (m Model) toActions() (Model, tea.Cmd) {
	m.screen = scrActions
	m.actions = actionsFor(m.cur.State)
	m.actList.cursor = min(m.actList.cursor, len(m.actions)-1)
	return m, nil
}

// Update handles messages. The frame it leaves behind pins the list offsets,
// so the next frame draws the lists where this one did.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	m, cmd := m.update(msg)
	m.render()
	return m, cmd
}

func (m Model) update(msg tea.Msg) (Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.termW, m.termH = msg.Width, msg.Height
		return m, nil

	case tea.KeyPressMsg:
		return m.handleKey(msg.String())

	case tea.MouseClickMsg:
		mo := msg.Mouse()
		if mo.Button != tea.MouseLeft {
			return m, nil
		}
		frame := m.render()
		if t, ok := frame.hitAt(mo.X, mo.Y); ok {
			return m.press(t)
		}
		return m, nil

	case refreshed:
		m.listErr = msg.err
		if msg.err == nil {
			m.vms = msg.vms
		}
		if m.vmList.cursor >= len(m.vms) {
			m.vmList.cursor = max(0, len(m.vms)-1)
		}
		if m.screen == scrActions {
			found := false
			for _, v := range m.vms {
				if v.Name == m.cur.Name {
					m.cur = v
					found = true
				}
			}
			if !found {
				m.screen = scrList
				m.notes = []string{m.cur.Name + " was removed."}
				return m, nil
			}
			return m.toActions()
		}
		return m, nil

	case opDone:
		m.screen = scrActions
		m.notes = msg.notes
		if msg.err != nil {
			m.notes = append(m.notes, msg.err.Error())
		}
		m2, _ := m.toActions()
		return m2, m.refreshCmd()

	case spinner.TickMsg:
		if m.screen == scrBusy {
			var cmd tea.Cmd
			m.spin, cmd = m.spin.Update(msg)
			return m, cmd
		}
	}
	return m, nil
}
