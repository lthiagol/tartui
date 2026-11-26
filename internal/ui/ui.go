// Package ui is the Bubble Tea front end. The screen has three fixed panes:
// a VM sidebar on the left, the current action or prompt in the middle, and a
// status panel on the right that always shows the selected VM.
//
// Every multi-step action is a chain of prompts. Each prompt hands its choice
// to a step function that either asks the next prompt or runs the work in the
// background.
package ui

import (
	"fmt"
	"image/color"
	"math"
	"strings"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"tartui/internal/config"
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

// actionsFor lists what a VM in this state can do.
func actionsFor(state string) []string {
	var out []string
	switch state {
	case "running":
		out = []string{actStop, actRestart, actSuspend, actKill}
	case "suspended":
		out = []string{actUnsuspend, actStop, actKill}
	case "stopped":
		out = []string{actStart}
	default:
		out = []string{actRefresh, actKill}
	}
	return append(out, actBack)
}

// option is one row of a prompt: label shown, value passed to the step.
type option struct{ label, value string }

// step receives the chosen value and returns the next screen and command.
type step func(m Model, value string) (Model, tea.Cmd)

type prompt struct {
	title  string
	opts   []option
	cursor int
	back   screen
	next   step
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

	vms        []manager.VMInfo
	listErr    error
	listCursor int // the VM selected in the sidebar; also the one the actions pane works on

	cur       manager.VMInfo
	actions   []string
	actCursor int
	notes     []string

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
	if m.listCursor < len(m.vms) {
		return m.vms[m.listCursor].Name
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
	m.ch = prompt{title: title, opts: opts, cursor: cursor, back: back, next: next}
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
	if m.actCursor >= len(m.actions) {
		m.actCursor = len(m.actions) - 1
	}
	return m, nil
}

// Update handles messages.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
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
		_, regs := m.render()
		for _, r := range regs {
			if mo.X >= r.x0 && mo.X < r.x1 && mo.Y >= r.y0 && mo.Y < r.y1 {
				return m.press(r)
			}
		}
		return m, nil

	case refreshed:
		m.listErr = msg.err
		if msg.err == nil {
			m.vms = msg.vms
		}
		if m.listCursor >= len(m.vms) {
			m.listCursor = max(0, len(m.vms)-1)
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
	}
	return m, nil
}

// press handles a click on a button: it moves the cursor to the button's
// row, then acts as the button's key.
func (m Model) press(r region) (Model, tea.Cmd) {
	if r.index >= 0 {
		switch m.screen {
		case scrList:
			m.listCursor = r.index
		case scrActions:
			m.actCursor = r.index
		case scrChoose:
			m.ch.cursor = r.index
		}
	}
	return m.handleKey(r.key)
}

func (m Model) keyList(k string) (Model, tea.Cmd) {
	switch k {
	case "up", "k":
		if m.listCursor > 0 {
			m.listCursor--
			return m, nil
		}
	case "down", "j":
		if m.listCursor < len(m.vms)-1 {
			m.listCursor++
			return m, nil
		}
	case "enter":
		if len(m.vms) == 0 {
			return m, nil
		}
		m.cur = m.vms[m.listCursor]
		m.notes = nil
		m.actCursor = 0
		m.actions = actionsFor(m.cur.State)
		m.screen = scrActions
		return m, m.refreshCmd()
	case "r":
		return m, m.refreshCmd()
	case "q":
		return m, tea.Quit
	}
	return m, nil
}

func (m Model) keyActions(k string) (Model, tea.Cmd) {
	switch k {
	case "up", "k":
		if m.actCursor > 0 {
			m.actCursor--
		}
	case "down", "j":
		if m.actCursor < len(m.actions)-1 {
			m.actCursor++
		}
	case "esc":
		m.screen = scrList
		m.notes = nil
		return m, m.refreshCmd()
	case "q":
		return m, tea.Quit
	case "enter":
		m.notes = nil
		return m.act(m.actions[m.actCursor])
	}
	return m, nil
}

func (m Model) keyChoose(k string) (Model, tea.Cmd) {
	n := len(m.ch.opts)
	switch k {
	case "up", "k", "left", "h":
		if m.ch.cursor > 0 {
			m.ch.cursor--
		}
	case "down", "j", "right", "l":
		if m.ch.cursor < n-1 {
			m.ch.cursor++
		}
	case "esc":
		m.screen = m.ch.back
		return m, nil
	case "enter":
		return m.ch.next(m, m.ch.opts[m.ch.cursor].value)
	}
	return m, nil
}

// act starts the flow for a menu entry.
func (m Model) act(action string) (Model, tea.Cmd) {
	name := m.cur.Name
	switch action {
	case actBack:
		m.screen = scrList
		return m, m.refreshCmd()
	case actRefresh:
		return m, m.refreshCmd()
	case actStart:
		return m.bootFlow(func(m Model, profile config.Profile, mode string) (Model, tea.Cmd) {
			return m.busy("Starting "+name+"...", func(mg *manager.Manager) error {
				if err := mg.ApplyProfile(name, profile.Name); err != nil {
					return err
				}
				return mg.Start(name, mode)
			})
		})
	case actRestart:
		state := m.cur.State
		return m.bootFlow(func(m Model, profile config.Profile, mode string) (Model, tea.Cmd) {
			return m.confirm("Restart "+name+"?", true, func(m Model) (Model, tea.Cmd) {
				return m.busy("Restarting "+name+"...", func(mg *manager.Manager) error {
					if err := mg.Stop(name, state); err != nil {
						return err
					}
					if err := mg.ApplyProfile(name, profile.Name); err != nil {
						return err
					}
					return mg.Start(name, mode)
				})
			})
		})
	case actStop:
		state := m.cur.State
		return m.confirm("Shut down "+name+"?", true, func(m Model) (Model, tea.Cmd) {
			return m.busy("Shutting down "+name+"...", func(mg *manager.Manager) error {
				return mg.Stop(name, state)
			})
		})
	case actSuspend:
		title := "Suspend " + name + "?"
		if warns := m.mgr.SuspendWarnings(name); len(warns) > 0 {
			title = strings.Join(warns, "\n") + "\n" + title
		}
		return m.confirm(title, true, func(m Model) (Model, tea.Cmd) {
			return m.busy("Suspending "+name+"...", func(mg *manager.Manager) error {
				return mg.Suspend(name)
			})
		})
	case actUnsuspend:
		if err := m.mgr.CheckResume(name); err != nil {
			m.notes = []string{err.Error()}
			return m, nil
		}
		if mode, ok := m.mgr.SavedMode(name); ok {
			return m.busy("Starting "+name+"...", func(mg *manager.Manager) error {
				return mg.Start(name, mode)
			})
		}
		return m.modePrompt(name, func(m Model, mode string) (Model, tea.Cmd) {
			return m.busy("Starting "+name+"...", func(mg *manager.Manager) error {
				return mg.Start(name, mode)
			})
		})
	case actKill:
		return m.confirm("Force kill "+name+"?", true, func(m Model) (Model, tea.Cmd) {
			return m.busy("Killing "+name+"...", func(mg *manager.Manager) error {
				return mg.ForceKill(name)
			})
		})
	}
	return m, nil
}

// bootFlow asks for a profile and a display mode, checks the host budget, and
// then calls next. Used by Start and Restart.
func (m Model) bootFlow(next func(m Model, profile config.Profile, mode string) (Model, tea.Cmd)) (Model, tea.Cmd) {
	name := m.cur.Name
	profiles, warns := m.mgr.Profiles()
	m.notes = warns

	def, reason := m.mgr.DefaultProfile(name, profiles)
	var opts []option
	cursor := 0
	for i, p := range profiles {
		tag := ""
		if p.Name == def {
			cursor = i
			tag = "  (" + reason + ")"
		}
		label := fmt.Sprintf("%-8s %s%s", p.Name,
			manager.ResourceLabel(p.CPUs, p.MemBytes()), tag)
		opts = append(opts, option{label, p.Name})
	}

	return m.choose(name+"  ·  resources for this boot", opts, cursor, scrActions,
		func(m Model, profileName string) (Model, tea.Cmd) {
			var profile config.Profile
			for _, p := range profiles {
				if p.Name == profileName {
					profile = p
				}
			}
			return m.modePrompt(name, func(m Model, mode string) (Model, tea.Cmd) {
				b, err := m.mgr.CheckBudget(name, profile.CPUs, profile.MemBytes())
				if err != nil {
					m.notes = []string{err.Error()}
					return m.toActions()
				}
				if !b.Over {
					return next(m, profile, mode)
				}
				return m.confirm(b.Message()+"\nStart "+name+" anyway?", false, func(m Model) (Model, tea.Cmd) {
					return next(m, profile, mode)
				})
			})
		})
}

// modePrompt asks for headless or window, then calls next.
func (m Model) modePrompt(name string, next func(m Model, mode string) (Model, tea.Cmd)) (Model, tea.Cmd) {
	return m.choose(name+"  ·  display is fixed until the next boot",
		[]option{{"Headless", modeHeadless}, {"With window", modeWindow}}, 0, scrActions,
		func(m Model, v string) (Model, tea.Cmd) { return next(m, v) })
}

// ---- view ----

// Catppuccin Macchiato (https://catppuccin.com/palette).
var (
	mMauve    = lipgloss.Color("#c6a0f6")
	mRed      = lipgloss.Color("#ed8796")
	mPeach    = lipgloss.Color("#f5a97f")
	mYellow   = lipgloss.Color("#eed49f")
	mGreen    = lipgloss.Color("#a6da95")
	mBlue     = lipgloss.Color("#8aadf4")
	mText     = lipgloss.Color("#cad3f5")
	mSubtext1 = lipgloss.Color("#b8c0e0")
	mSubtext0 = lipgloss.Color("#a5adcb")
	mOverlay1 = lipgloss.Color("#8087a2")
	mOverlay0 = lipgloss.Color("#6e738d")
	mSurface2 = lipgloss.Color("#5b6078")
	mSurface1 = lipgloss.Color("#494d64")
	mSurface0 = lipgloss.Color("#363a4f")
	mBase     = lipgloss.Color("#24273a")
)

// region is a clickable rectangle. A click acts as key, after the cursor of
// the screen moves to index (when index >= 0).
type region struct {
	x0, x1, y0, y1 int
	key            string
	index          int
}

// paint styles text. A nil background leaves the terminal's own.
func paint(s string, fg, bg color.Color, bold bool) string {
	st := lipgloss.NewStyle().Foreground(fg)
	if bg != nil {
		st = st.Background(bg)
	}
	if bold {
		st = st.Bold(true)
	}
	return st.Render(s)
}

// pill is a short label on a coloured background.
func pill(text string, bg color.Color) string {
	return lipgloss.NewStyle().Bold(true).Foreground(mBase).Background(bg).Padding(0, 1).Render(text)
}

func stateColor(state string) color.Color {
	switch state {
	case "running":
		return mGreen
	case "suspended":
		return mYellow
	case "stopped":
		return mOverlay1
	}
	return mRed
}

// stateDotBg is the state's marker, drawn on a background so it can sit on a highlight.
func stateDotBg(state string, bg color.Color) string {
	glyph := "?"
	switch state {
	case "running":
		glyph = "●"
	case "suspended":
		glyph = "◐"
	case "stopped":
		glyph = "○"
	}
	return paint(glyph, stateColor(state), bg, false)
}

func stateDot(state string) string { return stateDotBg(state, nil) }

// fillRow joins already-styled parts and pads the line to width, on bg.
func fillRow(parts []string, width int, bg color.Color) string {
	line := strings.Join(parts, "")
	pad := width - lipgloss.Width(line)
	if pad < 0 {
		pad = 0
	}
	return line + paint(strings.Repeat(" ", pad), mText, bg, false)
}

// rowBtn is a full-width tap target. parts gets the row's background so every
// segment shares it.
func rowBtn(width int, selected bool, parts func(bg color.Color) []string) string {
	var bg color.Color = mSurface0
	mark := " "
	if selected {
		bg = mSurface1
		mark = "▌"
	}
	segs := []string{paint(mark, mBlue, bg, false), paint(" ", mText, bg, false)}
	return fillRow(append(segs, parts(bg)...), width, bg)
}

// pillBtn is a wide confirm button.
func pillBtn(label string, selected bool) string {
	if selected {
		return paint("   "+label+"   ", mBase, mBlue, true)
	}
	return paint("   "+label+"   ", mSubtext1, mSurface0, false)
}

// panel draws a rounded box of exactly w x h cells, with the title set into
// the top border. Content lines are cut to fit, so a panel never changes size.
func panel(title, content string, w, h int, focused bool) string {
	edgeColor := mSurface2
	titleColor := mSubtext0
	if focused {
		edgeColor = mBlue
		titleColor = mBlue
	}
	edge := func(s string) string { return paint(s, edgeColor, nil, false) }
	inner := w - 2

	t := ""
	if title != "" {
		t = " " + truncate(title, inner-4) + " "
	}
	fill := inner - 1 - lipgloss.Width(t)
	if fill < 0 {
		fill = 0
	}
	top := edge("╭─") + paint(t, titleColor, nil, true) + edge(strings.Repeat("─", fill)) + edge("╮")

	lines := strings.Split(content, "\n")
	out := []string{top}
	for i := 0; i < h-2; i++ {
		line := ""
		if i < len(lines) {
			line = lines[i]
		}
		cell := lipgloss.NewStyle().MaxWidth(inner).Render(" " + line)
		if pad := inner - lipgloss.Width(cell); pad > 0 {
			cell += strings.Repeat(" ", pad)
		}
		out = append(out, edge("│")+cell+edge("│"))
	}
	out = append(out, edge("╰"+strings.Repeat("─", inner)+"╯"))
	return strings.Join(out, "\n")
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

// View renders the frame and turns on mouse clicks.
func (m Model) View() tea.View {
	out, _ := m.render()
	v := tea.NewView(out)
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	return v
}

// render builds the frame and the clickable regions. View and click handling
// both use it, so the buttons are always where they are drawn.
func (m Model) render() (string, []region) {
	w, h := m.size()
	bodyH := h - 2

	header := m.headerBar(w)
	footer, regs := m.footerBar(w, h-1)

	var body string
	if w < phoneBreak {
		panelStr, pr := m.mainPane(w, bodyH, 0, 1)
		body = panelStr
		regs = append(regs, pr...)
	} else {
		mainW := w - sideW
		panelStr, pr := m.mainPane(mainW, bodyH, sideW, 1)
		body = lipgloss.JoinHorizontal(lipgloss.Top, m.statusPane(sideW, bodyH), panelStr)
		regs = append(regs, pr...)
	}
	return lipgloss.JoinVertical(lipgloss.Left, header, body, footer), regs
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

func (m Model) headerBar(w int) string {
	running, cpus, mem := m.totals()
	sep := paint("  ·  ", mOverlay0, nil, false)
	left := pill("tartui", mMauve)
	var right string
	if w < phoneBreak {
		right = paint(fmt.Sprintf("%d/%d running", running, len(m.vms)), mGreen, nil, false) + sep +
			paint(fmt.Sprintf("%d vCPU · %s", cpus, gibText(mem)), mSubtext0, nil, false)
	} else {
		right = paint(fmt.Sprintf("%d VMs", len(m.vms)), mSubtext1, nil, false) + sep +
			paint(fmt.Sprintf("%d running", running), mGreen, nil, false) + sep +
			paint(fmt.Sprintf("host %d CPU · %s", m.mgr.Host.CPUs(), manager.FormatBytes(m.mgr.Host.MemBytes())), mSubtext0, nil, false)
	}
	gap := w - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		gap = 1
	}
	return lipgloss.NewStyle().MaxWidth(w).Render(left + strings.Repeat(" ", gap) + right)
}

type footBtn struct{ text, key string }

// footerButtons are the screen's footer buttons: text shown, and key pressed.
func (m Model) footerButtons() []footBtn {
	switch m.screen {
	case scrList:
		return []footBtn{{"r refresh", "r"}, {"q quit", "q"}}
	case scrActions:
		return []footBtn{{"esc back", "esc"}, {"q quit", "q"}}
	case scrChoose:
		return []footBtn{{"esc cancel", "esc"}}
	}
	return []footBtn{{"ctrl+c quit", "ctrl+c"}}
}

// footerBar draws the footer buttons on row y and returns their regions.
func (m Model) footerBar(w, y int) (string, []region) {
	var parts []string
	var regs []region
	x := 1
	for _, b := range m.footerButtons() {
		s := lipgloss.NewStyle().Foreground(mSubtext1).Background(mSurface0).Padding(0, 1).Render(b.text)
		regs = append(regs, region{x0: x, x1: x + lipgloss.Width(s), y0: y, y1: y + 1, key: b.key, index: -1})
		x += lipgloss.Width(s) + 1
		parts = append(parts, s)
	}
	line := " " + strings.Join(parts, " ")
	return lipgloss.NewStyle().MaxWidth(w).Render(line), regs
}

// sidebar-style status: every VM's size, then the totals of the running ones.
func (m Model) statusPane(w, h int) string {
	var b []string
	b = append(b, paint("  "+fmt.Sprintf("%-10s %3s %7s", "VM", "CPU", "MEM"), mOverlay1, nil, false))
	for _, v := range m.vms {
		cpu, memText := "-", "-"
		if v.CPUs > 0 {
			cpu = fmt.Sprint(v.CPUs)
			memText = manager.FormatBytes(v.MemBytes)
		}
		b = append(b, stateDot(v.State)+" "+
			paint(fmt.Sprintf("%-10s", truncate(v.Name, 10)), mText, nil, false)+" "+
			paint(fmt.Sprintf("%3s", cpu), mSubtext1, nil, false)+" "+
			paint(fmt.Sprintf("%7s", memText), mSubtext1, nil, false))
	}
	if len(m.vms) == 0 {
		b = append(b, paint("none", mOverlay1, nil, false))
	}
	running, cpus, mem := m.totals()
	b = append(b, "",
		stateDot("running")+paint(" running  ", mOverlay1, nil, false)+stateDot("suspended")+paint(" suspended", mOverlay1, nil, false),
		stateDot("stopped")+paint(" stopped", mOverlay1, nil, false),
		"",
		paint("Running VMs", mBlue, nil, true),
		paint(fmt.Sprintf("%d of %d", running, len(m.vms)), mText, nil, false),
		"",
		bar("vCPU", float64(cpus), float64(m.mgr.Host.CPUs()),
			fmt.Sprint(cpus), fmt.Sprint(m.mgr.Host.CPUs())),
		bar("memory", gibf(mem), gibf(m.mgr.Host.MemBytes()),
			gibText(mem), gibText(m.mgr.Host.MemBytes())),
	)
	return panel("Status", strings.Join(b, "\n"), w, h, false)
}

// bar draws used against capacity, with the values after it. Over capacity
// turns red; without a known capacity only the value is shown.
func bar(label string, used, capacity float64, usedText, capText string) string {
	const cells = 8
	lab := paint(fmt.Sprintf("%-7s", label), mSubtext0, nil, false)
	if capacity <= 0 {
		return lab + paint(usedText, mText, nil, false)
	}
	ratio := used / capacity
	filled := int(math.Round(math.Min(ratio, 1) * cells))
	col := mBlue
	switch {
	case ratio > 1:
		col = mRed
	case ratio > 0.75:
		col = mYellow
	}
	graph := paint(strings.Repeat("█", filled), col, nil, false) +
		paint(strings.Repeat("░", cells-filled), mSurface1, nil, false)
	return lab + graph + " " + paint(usedText+"/"+capText, mText, nil, false)
}

// gibf is a byte count in GiB.
func gibf(b uint64) float64 { return float64(b) / (1 << 30) }

func gibText(b uint64) string {
	g := gibf(b)
	if g < 10 {
		return fmt.Sprintf("%.1fG", g)
	}
	return fmt.Sprintf("%.0fG", g)
}

// pane collects a panel's lines and the buttons on them. Button positions are
// relative to the panel: x from its left edge, y from its first content line.
type pane struct {
	lines []string
	regs  []region
}

func (p *pane) text(s string) { p.lines = append(p.lines, s) }

// button adds a clickable area on the last line.
func (p *pane) button(x0, x1 int, key string, index int) {
	y := len(p.lines) - 1
	p.regs = append(p.regs, region{x0: x0, x1: x1, y0: y, y1: y + 1, key: key, index: index})
}

// row adds a full-width tap target: the panel's inside, from one column in
// to one column before the right border.
func (p *pane) row(s string, width int, key string, index int) {
	p.text(s)
	p.button(1, width-1, key, index)
}

// mainPane is the VM list, the action menu, a prompt or the spinner, in a
// panel at (px, py) of the frame.
func (m Model) mainPane(w, h, px, py int) (string, []region) {
	cw := w - 4
	p := &pane{}
	title := "Virtual machines"
	switch m.screen {
	case scrList:
		if m.listErr != nil {
			p.text(paint("tart list failed: "+m.listErr.Error(), mRed, nil, false))
			p.text("")
		}
		if len(m.vms) == 0 && m.listErr == nil {
			p.text(paint("No local Tart virtual machines.", mOverlay1, nil, false))
		}
		for i, v := range m.vms {
			v := v
			p.row(rowBtn(cw, i == m.listCursor, func(bg color.Color) []string {
				cpu, mem := "-", "-"
				if v.CPUs > 0 {
					cpu = fmt.Sprintf("%d vCPU", v.CPUs)
					mem = manager.FormatBytes(v.MemBytes)
				}
				nameStyle := mSubtext1
				if i == m.listCursor {
					nameStyle = mText
				}
				return []string{
					stateDotBg(v.State, bg), paint(" ", mText, bg, false),
					paint(fmt.Sprintf("%-12s", truncate(v.Name, 12)), nameStyle, bg, i == m.listCursor),
					paint(fmt.Sprintf("%-8s", cpu), mSubtext0, bg, false),
					paint(mem, mSubtext0, bg, false),
				}
			}), w, "enter", i)
		}

	case scrActions:
		title = m.cur.Name
		p.text(pill(m.cur.State, stateColor(m.cur.State)))
		p.text("")
		for i, a := range m.actions {
			a := a
			p.row(rowBtn(cw, i == m.actCursor, func(bg color.Color) []string {
				return []string{paint(a, actionColor(a), bg, i == m.actCursor)}
			}), w, "enter", i)
		}
		for _, n := range m.notes {
			p.text("")
			p.text(paint("• "+n, mPeach, nil, false))
		}

	case scrChoose:
		title = m.cur.Name
		lines := strings.Split(m.ch.title, "\n")
		for i, l := range lines {
			if i == len(lines)-1 {
				p.text(paint(l, mText, nil, true))
				p.text("")
			} else {
				p.text(paint(l, mPeach, nil, false))
			}
		}
		if len(m.ch.opts) == 2 && m.ch.opts[0].value == yes {
			yesBtn := pillBtn(m.ch.opts[0].label, m.ch.cursor == 0)
			noBtn := pillBtn(m.ch.opts[1].label, m.ch.cursor == 1)
			p.text(yesBtn + "  " + noBtn)
			yw := lipgloss.Width(yesBtn)
			// Content starts two columns in: border and padding.
			p.button(2, 2+yw, "enter", 0)
			p.button(2+yw+2, 2+yw+2+lipgloss.Width(noBtn), "enter", 1)
		} else {
			for i, o := range m.ch.opts {
				o := o
				p.row(rowBtn(cw, i == m.ch.cursor, func(bg color.Color) []string {
					return []string{paint(o.label, mText, bg, i == m.ch.cursor)}
				}), w, "enter", i)
			}
		}

	case scrBusy:
		title = m.cur.Name
		p.text(paint(m.spin.View(), mMauve, nil, false) + " " + paint(m.busyTitle, mText, nil, true))
	}

	// Button x is from the panel's left edge; line y is from its first content
	// row, one row below the top border.
	regs := make([]region, 0, len(p.regs))
	for _, r := range p.regs {
		r.x0 += px
		r.x1 += px
		r.y0 += py + 1
		r.y1 += py + 1
		regs = append(regs, r)
	}
	return panel(title, strings.Join(p.lines, "\n"), w, h, true), regs
}

// actionColor colours a menu entry by what it does.
func actionColor(a string) color.Color {
	switch a {
	case actKill:
		return mRed
	case actStop, actSuspend, actRestart:
		return mPeach
	case actStart, actUnsuspend:
		return mGreen
	case actBack:
		return mOverlay1
	}
	return mText
}

func truncate(s string, n int) string {
	r := []rune(s)
	if n < 1 {
		return ""
	}
	if len(r) <= n {
		return s
	}
	if n == 1 {
		return string(r[:1])
	}
	return string(r[:n-1]) + "…"
}
