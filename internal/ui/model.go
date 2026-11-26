// Package ui is the Bubble Tea front end. Wide terminals (80 columns and up)
// show the VM list on the left and the selected VM's detail beside it. Narrower
// ones show one pane at a time: the list, or the detail that a tap on a row
// opened.
//
// The detail shows the VM's action bar, a prompt (one step of a flow, with a
// breadcrumb) or a busy line. Nothing that calls tart or the host runs in Update
// or View: it runs in a tea.Cmd, one manager call at a time, and its result
// message continues the flow.
//
// The lists scroll with their cursor, and the activity log with the mouse wheel.
//
// Files: model.go holds the state, the message loop and the manager calls,
// flow.go the actions and their prompts, keys.go the key, click and wheel
// routing, view.go the frame and keybar, components.go the panes, block.go the
// layout primitive that carries click targets, and theme.go every colour.
package ui

import (
	"image/color"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"

	"tartui/internal/manager"
)

// focus is where keys go. On a wide terminal both panes are drawn and the focus
// says which one takes keys. On a phone the focus is the screen: the list, or the
// detail that the list pushed.
type focus int

const (
	focusList focus = iota
	focusDetail
)

// detailMode is what the detail pane shows.
type detailMode int

const (
	dActions detailMode = iota // the action bar
	dPrompt                    // one step of a flow, with its breadcrumb
	dBusy                      // a lookup ("Checking…") or an operation
)

// Menu labels. They are also the flow names the breadcrumbs show.
const (
	actStart     = "Start"
	actRestart   = "Restart"
	actStop      = "Stop"
	actSuspend   = "Suspend"
	actUnsuspend = "Unsuspend"
	actKill      = "Force kill"
	actRefresh   = "Refresh"
)

// Values offered by the mode and confirm prompts.
const (
	modeHeadless = "headless"
	modeWindow   = "window"
	yes          = "yes"
	no           = "no"
)

// Layout. The frame is the terminal size, and every pane has a set size, so the
// screen does not change between views. Below phoneBreak columns there is one
// pane at a time, and the VM list is a column of tap targets.
const (
	minW       = 40 // phone-sized terminals work down to this width
	minH       = 16
	phoneBreak = 80 // narrower than this: one pane at a time
)

// refreshEvery is how often an idle UI reads the VMs again.
const refreshEvery = 3 * time.Second

// toastFor is how long an operation's result stays on the keybar.
const toastFor = 5 * time.Second

// option is one row of a prompt: the label shown, the value passed to the step,
// and a tag drawn dimmed after the label.
type option struct{ label, value, tag string }

// stepFn receives the chosen value and returns the next screen and command.
type stepFn func(m Model, value string) (Model, tea.Cmd)

// prompt is one step of a flow, shown in the detail pane.
type prompt struct {
	flow  string // the action the flow is for, as the breadcrumb names it
	step  string // this step: "Profile", "Display" or "Confirm"
	title string // the question. Lines before the last are warnings, drawn in peach.
	opts  []option
	list  listView
	next  stepFn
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

// vmSettings is what tartui remembers about a VM: the profile it was last booted
// with and its display mode. Empty when unknown.
type vmSettings struct{ profile, mode string }

// refreshed is a read of the VM list, with each running VM's host usage and each
// VM's settings. A usage that could not be read is absent from usage, so it
// shows as unknown.
type refreshed struct {
	vms      []manager.VMInfo
	err      error
	usage    map[string]hostUse
	settings map[string]vmSettings
}

// opDone is a finished operation: the VM it was for, its notes and error, the VM
// list read after it, and the past tense of the action for the toast.
type opDone struct {
	vm    string
	notes []string
	err   error
	fresh refreshed
	past  string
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

// opRun is an operation on the busy screen, for the VM vm. Its progress lines go
// down ch as they are logged. The operation writes the other fields before it
// closes ch, so the reader sees them once the channel is closed.
type opRun struct {
	ch    chan string
	vm    string
	past  string
	notes []string
	err   error
	fresh refreshed
}

// toast is the result line on the keybar, shown until toastFor has passed. When
// the keybar is too narrow for text, it shows short (the glyph and the VM name),
// then glyph alone. Either may be empty, and then the toast has no such form.
type toast struct {
	text, short, glyph string
	color              color.Color
	at                 time.Time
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
	toast       toast

	termW, termH int
	focus        focus

	vms      []manager.VMInfo
	listErr  error
	usage    map[string]hostUse    // running VMs' host usage, by name
	settings map[string]vmSettings // each VM's last profile and display mode
	vmList   listView              // the VM list; its cursor is the VM the detail shows

	cur       manager.VMInfo // the VM the detail is on
	mode      detailMode
	actions   []string // the action bar, for cur's state
	actCursor int
	notes     []string // notes about the VM notesVM
	notesVM   string
	actOff    int      // lines the activity log is scrolled up from its newest; 0 shows the newest
	warns     []string // profile warnings, shown on the boot prompts until the flow ends

	// inflight is set while a manager call runs. Other calls wait in queue, so
	// at most one is in flight. A refresh that comes while one runs is skipped;
	// the timer reads the VMs again soon.
	inflight bool
	queue    []tea.Cmd
	seq      int // the flow that started the last lookup; results of older flows are dropped

	ch        prompt   // the prompt shown in dPrompt mode
	steps     []prompt // the flow's earlier prompts; esc goes back through them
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

// readVMs lists the VMs, the settings of each and the host usage of each
// running one.
func readVMs(mg *manager.Manager) refreshed {
	vms, err := mg.List()
	r := refreshed{vms: vms, err: err, usage: map[string]hostUse{}, settings: map[string]vmSettings{}}
	for _, v := range vms {
		var s vmSettings
		s.profile, _ = mg.Store.LastProfile(v.Name)
		s.mode, _ = mg.Store.Mode(v.Name)
		r.settings[v.Name] = s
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
	m.mode = dBusy
	m.busyTitle = "Checking…"
	m.op = nil
	m.live = nil
	run := func() tea.Msg {
		v := look(mgr)
		return lookupDone{seq: seq, apply: func(m Model) (Model, tea.Cmd) { return then(m, v) }}
	}
	return m.call(tea.Batch(m.spin.Tick, run))
}

// busy runs fn in the background behind a spinner, then returns to the actions.
// The progress lines fn logs with Say reach the busy screen as they come, and the
// VM list is read again after fn, so the actions reflect the result. past is the
// action in the past tense, for the toast: "started".
func (m Model) busy(title, past string, fn func(mg *manager.Manager) error) (Model, tea.Cmd) {
	mgr := m.mgr
	r := &opRun{ch: make(chan string, 64), vm: m.cur.Name, past: past}
	m.mode = dBusy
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
		return opDone{vm: r.vm, notes: r.notes, err: r.err, fresh: r.fresh, past: r.past}
	}
}

// setNotes shows lines about vm. Notes belong to one VM: the detail shows them
// only while that VM is the current one. New notes show from the newest line.
func (m *Model) setNotes(vm string, lines ...string) {
	m.notes = lines
	m.notesVM = vm
	m.actOff = 0
}

// say shows a result on the keybar for toastFor, in text or its short forms.
func (m *Model) say(text, short, glyph string, c color.Color) {
	m.toast = toast{text: text, short: short, glyph: glyph, color: c, at: m.now()}
}

// setCur makes v the VM the detail shows, and rebuilds its action bar from v's
// state. For the same VM the cursor stays on the same action when that action is
// still in the bar, else it goes to the first. Another VM starts at the first,
// and with its activity log at the newest line. No VM has no actions.
func (m *Model) setCur(v manager.VMInfo) {
	same := v.Name == m.cur.Name
	label := ""
	if same && m.actCursor < len(m.actions) {
		label = m.actions[m.actCursor]
	}
	if !same {
		m.actOff = 0
	}
	m.cur = v
	m.actions = nil
	if v.Name != "" {
		m.actions = actionsFor(v.State)
	}
	m.actCursor = 0
	for i, a := range m.actions {
		if same && a == label {
			m.actCursor = i
			break
		}
	}
}

// selectVM makes the i-th VM the one the list cursor and the detail are on.
func (m *Model) selectVM(i int) {
	m.vmList.cursor = i
	m.setCur(m.vms[i])
}

// applyVMs takes in a read of the VMs. A failed read keeps the list it had. The
// detail follows its VM when the list moves it. It returns the name of the VM the
// detail was on when that VM has gone, or "".
func (m *Model) applyVMs(r refreshed) string {
	m.listErr = r.err
	if r.err != nil {
		return ""
	}
	m.vms, m.usage, m.settings = r.vms, r.usage, r.settings
	m.lastRefresh = m.now()
	for i, v := range m.vms {
		if v.Name == m.cur.Name {
			m.vmList.cursor = i
			m.setCur(v)
			return ""
		}
	}
	gone := m.cur.Name
	m.vmList.cursor = min(max(m.vmList.cursor, 0), max(len(m.vms)-1, 0))
	if len(m.vms) > 0 {
		m.setCur(m.vms[m.vmList.cursor])
	} else {
		m.setCur(manager.VMInfo{})
	}
	return gone
}

// gone takes the detail back to the list, since the VM it was on has been removed.
// A lookup still on its way for that flow is dropped, and so is any call queued
// behind it. Callers do not use it while an operation runs or waits: the
// operation reports the removal when it ends.
func (m Model) gone(name string) Model {
	m.seq++
	m.queue = nil
	m.focus = focusList
	m, _ = m.toActions()
	m.say(name+" was removed.", "", "", theme.Warn)
	return m
}

// listHas reports whether the list has a VM of that name.
func listHas(vms []manager.VMInfo, name string) bool {
	for _, v := range vms {
		if v.Name == name {
			return true
		}
	}
	return false
}

// firstLine is the first line of an error, for the toast.
func firstLine(err error) string {
	s, _, _ := strings.Cut(err.Error(), "\n")
	return s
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
		if t, ok := m.render().hitAt(mo.X, mo.Y); ok {
			return m.press(t)
		}
		return m, nil

	case tea.MouseWheelMsg:
		mo := msg.Mouse()
		switch mo.Button {
		case tea.MouseWheelUp:
			return m.wheel(mo.X, mo.Y, -1)
		case tea.MouseWheelDown:
			return m.wheel(mo.X, mo.Y, 1)
		}
		return m, nil

	case tickMsg:
		m.ticking = false
		m, next := m.armTick()
		if m.toast.text != "" && m.now().Sub(m.toast.at) >= toastFor {
			m.toast = toast{}
		}
		if m.mode == dBusy {
			return m, next
		}
		m2, c := m.refreshNow()
		if c != nil {
			c = tea.Batch(c, m2.spin.Tick)
		}
		return m2, tea.Batch(next, c)

	case refreshed:
		m, next := m.done()
		// While an operation runs or waits, its end reports a removed VM instead.
		if name := m.applyVMs(msg); name != "" && m.op == nil {
			m = m.gone(name)
		}
		return m, next

	case opDone:
		m, next := m.done()
		m.op = nil
		notes := msg.notes
		if msg.err != nil {
			notes = append(notes, msg.err.Error())
		}
		removed := m.applyVMs(msg.fresh)
		if msg.vm != "" && msg.fresh.err == nil && !listHas(msg.fresh.vms, msg.vm) {
			removed = msg.vm
		}
		m.setNotes(msg.vm, notes...)
		m, _ = m.toActions()
		switch {
		case removed != "":
			m = m.gone(removed)
		case msg.err != nil:
			m.say("✗ "+firstLine(msg.err), "", "✗", theme.Danger)
		default:
			m.say("✓ "+msg.vm+" "+msg.past, "✓ "+msg.vm, "✓", theme.Good)
		}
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
		// The spinner animates while an operation or a lookup runs, and while a
		// refresh does.
		if m.mode == dBusy || m.inflight {
			var cmd tea.Cmd
			m.spin, cmd = m.spin.Update(msg)
			return m, cmd
		}
	}
	return m, nil
}
