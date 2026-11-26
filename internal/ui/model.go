// Package ui is the Bubble Tea front end. Wide terminals (80 columns and up)
// show a status sidebar on the left and the main pane beside it. Narrower ones
// show the main pane alone, one column of tap targets, with the totals in the
// header.
//
// The main pane holds the VM list, the action menu, a prompt or a spinner.
// Every multi-step action is a chain of prompts. Each prompt hands its choice
// to a step function that either asks the next prompt or runs the work in the
// background. Nothing that calls tart or the host runs in Update or View: it
// runs in a tea.Cmd, one manager call at a time, and its result message
// continues the flow.
//
// Files: model.go holds the state, the message loop and the manager calls,
// flow.go the actions and their prompts, keys.go the key and click routing,
// view.go the frame, components.go the parts of the frame, block.go the layout
// primitive that carries click targets, and theme.go every colour.
package ui

import (
	"time"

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

// refreshEvery is how often an idle UI reads the VMs again.
const refreshEvery = 3 * time.Second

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

// hostUse is a running VM's cost to the host.
type hostUse struct {
	cpu float64
	rss uint64
}

// refreshed is a read of the VM list, with each running VM's host usage. A
// usage that could not be read is absent from usage, so it shows as unknown.
type refreshed struct {
	vms   []manager.VMInfo
	err   error
	usage map[string]hostUse
}

// opDone is a finished operation: its notes and error, and the VM list read
// after it.
type opDone struct {
	notes []string
	err   error
	fresh refreshed
}

// progressMsg is one progress line from a running operation.
type progressMsg struct {
	run  *opRun
	line string
}

// tickMsg is the refresh timer going off.
type tickMsg struct{}

// lookupDone is a finished lookup. apply continues the flow that started it
// with the lookup's result.
type lookupDone struct {
	seq   int
	apply func(m Model) (Model, tea.Cmd)
}

// opRun is an operation on the busy screen. Its progress lines go down ch as
// they are logged. The operation writes the other fields before it closes ch,
// so the reader sees them once the channel is closed.
type opRun struct {
	ch    chan string
	notes []string
	err   error
	fresh refreshed
}

// Model is the whole UI state.
type Model struct {
	mgr *manager.Manager

	// Host totals, read once in New. Drawing uses these, never the host.
	hostCPUs int
	hostMem  uint64

	// now and the refresh interval are fields so tests can fix the clock and
	// turn the timer off. Tests send tickMsg themselves.
	now         func() time.Time
	every       time.Duration
	ticking     bool // a refresh tick is armed
	lastRefresh time.Time

	termW, termH int
	screen       screen

	vms     []manager.VMInfo
	listErr error
	usage   map[string]hostUse // running VMs' host usage, by name
	vmList  listView           // the VM list; the cursor is also the VM the actions work on

	cur     manager.VMInfo
	actions []string
	actList listView
	notes   []string // notes about the VM notesVM
	notesVM string
	warns   []string // profile warnings, shown on the boot prompts until the flow ends

	// inflight is set while a manager call runs. Other calls wait in queue, so
	// at most one is in flight. A refresh that comes while one runs is skipped;
	// the timer reads the VMs again soon.
	inflight bool
	queue    []tea.Cmd
	seq      int // the flow that started the last lookup; results of older flows are dropped

	ch        prompt
	spin      spinner.Model
	busyTitle string
	op        *opRun   // the operation on the busy screen; nil while a lookup runs
	live      []string // the operation's latest progress lines
}

// New returns the UI for a manager. Init starts the first read of the VMs, so
// one manager call is in flight from the start.
func New(mgr *manager.Manager) Model {
	return Model{
		mgr:      mgr,
		hostCPUs: mgr.Host.CPUs(),
		hostMem:  mgr.Host.MemBytes(),
		now:      time.Now,
		every:    refreshEvery,
		inflight: true,
		spin:     spinner.New(spinner.WithSpinner(spinner.Dot)),
	}
}

// Init loads the VM list. The refresh timer starts with the first window size.
func (m Model) Init() tea.Cmd {
	return m.refreshCmd()
}

// refreshCmd reads the VMs.
func (m Model) refreshCmd() tea.Cmd {
	mgr := m.mgr
	return func() tea.Msg { return readVMs(mgr) }
}

// readVMs lists the VMs and reads the host usage of each running one.
func readVMs(mg *manager.Manager) refreshed {
	vms, err := mg.List()
	r := refreshed{vms: vms, err: err, usage: map[string]hostUse{}}
	for _, v := range vms {
		if v.State != "running" {
			continue
		}
		if cpu, rss, ok := mg.HostUsage(v.Name); ok {
			r.usage[v.Name] = hostUse{cpu, rss}
		}
	}
	return r
}

// call starts a manager call, or queues it behind the one in flight.
func (m Model) call(c tea.Cmd) (Model, tea.Cmd) {
	if m.inflight {
		m.queue = append(m.queue, c)
		return m, nil
	}
	m.inflight = true
	return m, c
}

// done ends the manager call whose result has arrived, and starts the next
// queued call, if any.
func (m Model) done() (Model, tea.Cmd) {
	m.inflight = false
	if len(m.queue) == 0 {
		return m, nil
	}
	next := m.queue[0]
	m.queue = m.queue[1:]
	return m.call(next)
}

// refreshNow reads the VMs, unless a manager call is already in flight.
func (m Model) refreshNow() (Model, tea.Cmd) {
	if m.inflight {
		return m, nil
	}
	return m.call(m.refreshCmd())
}

// armTick starts the refresh timer, unless it is already running.
func (m Model) armTick() (Model, tea.Cmd) {
	if m.ticking || m.every <= 0 {
		return m, nil
	}
	m.ticking = true
	return m, tea.Tick(m.every, func(time.Time) tea.Msg { return tickMsg{} })
}

// lookup runs look behind the "Checking…" screen, then calls then with what it
// found. Keys other than esc are ignored until it returns. Esc cancels the flow,
// and a result that comes back after that is dropped.
func lookup[T any](m Model, look func(mg *manager.Manager) T, then func(m Model, v T) (Model, tea.Cmd)) (Model, tea.Cmd) {
	m.seq++
	seq := m.seq
	mgr := m.mgr
	m.screen = scrBusy
	m.busyTitle = "Checking…"
	m.op = nil
	m.live = nil
	run := func() tea.Msg {
		v := look(mgr)
		return lookupDone{seq: seq, apply: func(m Model) (Model, tea.Cmd) { return then(m, v) }}
	}
	return m.call(tea.Batch(m.spin.Tick, run))
}

// busy runs fn in the background behind a spinner, then returns to the actions
// menu. The progress lines fn logs with Say reach the busy screen as they come,
// and the VM list is read again after fn, so the menu reflects the result.
func (m Model) busy(title string, fn func(mg *manager.Manager) error) (Model, tea.Cmd) {
	mgr := m.mgr
	r := &opRun{ch: make(chan string, 64)}
	m.screen = scrBusy
	m.busyTitle = title
	m.op = r
	m.live = nil
	run := func() tea.Msg {
		mg := *mgr
		mg.Say = func(s string) {
			r.notes = append(r.notes, s)
			r.ch <- s
		}
		r.err = fn(&mg)
		r.fresh = readVMs(&mg)
		close(r.ch)
		return nil
	}
	return m.call(tea.Batch(m.spin.Tick, run, waitOp(r)))
}

// waitOp waits for the operation's next progress line. Once the operation has
// closed the channel, it returns the result, after every line.
func waitOp(r *opRun) tea.Cmd {
	return func() tea.Msg {
		line, ok := <-r.ch
		if ok {
			return progressMsg{run: r, line: line}
		}
		return opDone{notes: r.notes, err: r.err, fresh: r.fresh}
	}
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

// toActions shows the actions menu for the current VM's state. Leaving a flow
// for it ends the flow's warnings.
func (m Model) toActions() (Model, tea.Cmd) {
	m.screen = scrActions
	m.warns = nil
	m.actions = actionsFor(m.cur.State)
	m.actList.cursor = min(m.actList.cursor, len(m.actions)-1)
	return m, nil
}

// setNotes shows lines about vm. Notes belong to one VM: the actions and prompt
// screens show them only while that VM is the current one.
func (m *Model) setNotes(vm string, lines ...string) {
	m.notes = lines
	m.notesVM = vm
}

// applyVMs takes in a read of the VMs. A failed read keeps the list it had. It
// reports whether the VM the flow is on has gone.
func (m *Model) applyVMs(r refreshed) bool {
	m.listErr = r.err
	if r.err != nil {
		return false
	}
	m.vms, m.usage = r.vms, r.usage
	m.lastRefresh = m.now()
	if m.vmList.cursor >= len(m.vms) {
		m.vmList.cursor = max(0, len(m.vms)-1)
	}
	for _, v := range m.vms {
		if v.Name == m.cur.Name {
			m.cur = v
			return false
		}
	}
	return true
}

// gone takes the UI back to the list, with a note that the current VM was removed.
func (m Model) gone(notes []string) Model {
	m.screen = scrList
	m.setNotes(m.cur.Name, append(notes, m.cur.Name+" was removed.")...)
	return m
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
		// Only a terminal sends a size, so the timer runs only where there is one.
		return m.armTick()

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

	case tickMsg:
		m.ticking = false
		m, next := m.armTick()
		if m.screen == scrBusy {
			return m, next
		}
		m2, c := m.refreshNow()
		return m2, tea.Batch(next, c)

	case refreshed:
		m, next := m.done()
		removed := m.applyVMs(msg)
		switch {
		case removed && m.screen == scrActions:
			return m.gone(nil), next
		case m.screen == scrActions:
			m, _ = m.toActions()
		}
		return m, next

	case opDone:
		m, next := m.done()
		m.op = nil
		notes := msg.notes
		if msg.err != nil {
			notes = append(notes, msg.err.Error())
		}
		if m.applyVMs(msg.fresh) {
			return m.gone(notes), next
		}
		m.setNotes(m.cur.Name, notes...)
		m, _ = m.toActions()
		return m, next

	case progressMsg:
		m.live = append(m.live, msg.line)
		return m, waitOp(msg.run)

	case lookupDone:
		m, next := m.done()
		if msg.seq != m.seq {
			return m, next // the flow was cancelled
		}
		m2, c := msg.apply(m)
		return m2, tea.Batch(next, c)

	case spinner.TickMsg:
		if m.screen == scrBusy {
			var cmd tea.Cmd
			m.spin, cmd = m.spin.Update(msg)
			return m, cmd
		}
	}
	return m, nil
}

func (m Model) selectedName() string {
	if m.vmList.cursor < len(m.vms) {
		return m.vms[m.vmList.cursor].Name
	}
	return ""
}
