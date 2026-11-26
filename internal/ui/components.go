package ui

import (
	"fmt"
	"image/color"
	"math"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// listView is a list's cursor and scroll offset. The Model keeps one per list,
// so a list keeps its place from frame to frame.
type listView struct {
	cursor int // the selected item
	offset int // the first item drawn; items above it are scrolled out of view
}

// rows fits n items in h lines and keeps the cursor among them. It returns the
// items to draw, [from, to). When items are hidden above or below, a line of
// the h shows "↑ N more" or "↓ N more" instead (see listShape). The offset is
// pulled back when the list is at the bottom and leaves lines empty.
func (l *listView) rows(n, h int) (from, to int) {
	if n <= 0 {
		*l = listView{}
		return 0, 0
	}
	l.cursor = min(max(l.cursor, 0), n-1)
	if n <= h {
		l.offset = 0
		return 0, n
	}
	l.offset = min(max(l.offset, 0), n-1)
	if l.cursor < l.offset {
		l.offset = l.cursor
	}
	for l.cursor >= listEnd(l.offset, n, h) {
		l.offset++
	}
	for l.offset > 0 && listEnd(l.offset-1, n, h) == n {
		l.offset--
	}
	return l.offset, listEnd(l.offset, n, h)
}

// listShape is how a list that starts at off draws in h lines: its items end
// at to, and up and down say whether a "↑" or "↓" line is drawn. The items
// always include a row, so the cursor's row can be drawn. At h of 1 there is
// no room for a "↑" or "↓" line. At h of 2 only one fits beside the row, and
// the side with more items hidden gets it; a tie goes above.
func listShape(off, n, h int) (up, down bool, to int) {
	if h <= 1 {
		return false, false, min(off+1, n)
	}
	avail := h
	if off > 0 {
		up = true
		avail--
	}
	if off+avail < n {
		down = true
		avail--
	}
	if up && down && avail < 1 {
		if off >= n-off-1 {
			down = false
		} else {
			up = false
		}
		avail = 1
	}
	return up, down, min(off+avail, n)
}

// listEnd is where the items drawn end when the list starts at off and has h
// lines.
func listEnd(off, n, h int) int {
	_, _, to := listShape(off, n, h)
	return to
}

// listBlock draws the rows of a list that fit in h lines, at width w. Each row
// is a click target of the given kind, with its index. row gives a row's
// content, one column in from the left edge.
func listBlock(l *listView, n, h, w int, kind string, row func(i int) string) Block {
	from, to := l.rows(n, h)
	up, down, _ := listShape(from, n, h)
	var parts []Block
	if up {
		parts = append(parts, textBlock([]string{" " + paint(fmt.Sprintf("↑ %d more", from), theme.Muted, nil, false)}, w))
	}
	for i := from; i < to; i++ {
		b := textBlock([]string{" " + row(i)}, w)
		b.hits = []hit{{0, 0, w, 1, target{kind: kind, index: i}}}
		parts = append(parts, b)
	}
	if down {
		parts = append(parts, textBlock([]string{" " + paint(fmt.Sprintf("↓ %d more", n-to), theme.Muted, nil, false)}, w))
	}
	return vstack(parts...)
}

// blocksHeight is the lines the blocks take, stacked.
func blocksHeight(bs []Block) int {
	h := 0
	for _, b := range bs {
		h += b.h
	}
	return h
}

// styled returns a function that styles a line of text in a colour.
func styled(fg color.Color, bold bool) func(string) string {
	return func(s string) string { return paint(s, fg, nil, bold) }
}

// paneLines wraps s to w cells, one column in from the left edge, each line
// styled by style.
func paneLines(s string, w int, style func(string) string) []string {
	var out []string
	for _, l := range wrap(s, w) {
		out = append(out, " "+style(l))
	}
	return out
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

// fillRow joins already-styled parts and pads the line to width, on bg.
func fillRow(parts []string, width int, bg color.Color) string {
	line := strings.Join(parts, "")
	pad := width - lipgloss.Width(line)
	if pad < 0 {
		pad = 0
	}
	return line + paint(strings.Repeat(" ", pad), theme.Text, bg, false)
}

// rowBtn is a full-width tap target. parts gets the row's background so every
// segment shares it.
func rowBtn(width int, selected bool, parts func(bg color.Color) []string) string {
	var bg color.Color = theme.RowBg
	mark := " "
	if selected {
		bg = theme.SelBg
		mark = "▌"
	}
	return fillRow(append([]string{paint(mark, theme.Focus, bg, false)}, parts(bg)...), width, bg)
}

// pillBtn is a wide confirm button.
func pillBtn(label string, selected bool) string {
	if selected {
		return paint("   "+label+"   ", theme.OnAccent, theme.Focus, true)
	}
	return paint("   "+label+"   ", theme.Sub, theme.RowBg, false)
}

// gauge is cells of ▰ for used out of total, then ▱ for the rest. It turns
// yellow above 75 % and red above 100 %. A total of 0 is unknown: no fill.
func gauge(used, total float64, cells int) string {
	filled := 0
	col := theme.Focus
	if total > 0 {
		ratio := used / total
		filled = int(math.Round(math.Min(ratio, 1) * float64(cells)))
		switch {
		case ratio > 1:
			col = theme.Danger
		case ratio > 0.75:
			col = theme.Caution
		}
	}
	return paint(strings.Repeat("▰", filled), col, nil, false) +
		paint(strings.Repeat("▱", cells-filled), theme.Track, nil, false)
}

// gibf is a byte count in GiB.
func gibf(b uint64) float64 { return float64(b) / (1 << 30) }

// gibText is a byte count in GiB with one decimal below 10: "4.0G", "10G".
func gibText(b uint64) string {
	g := gibf(b)
	if g < 10 {
		return fmt.Sprintf("%.1fG", g)
	}
	return fmt.Sprintf("%.0fG", g)
}

// gibShort is a byte count in GiB without a unit: "4", "2.5".
func gibShort(b uint64) string {
	g := gibf(b)
	if g == math.Trunc(g) {
		return fmt.Sprintf("%.0f", g)
	}
	return fmt.Sprintf("%.1f", g)
}

// errBlock is the list error, wrapped to the pane.
func errBlock(err error, iw int) Block {
	return textBlock(paneLines("tart list failed: "+err.Error(), iw-2, styled(theme.Danger, false)), iw)
}

// listPane is the VM list in a bordered pane of w x h. The list scrolls in the
// space the error above it leaves.
func (m *Model) listPane(w, h int) Block {
	iw := w - 2 // inside the border
	tw := iw - 1
	var head []Block
	if m.listErr != nil {
		head = append(head, errBlock(m.listErr, iw), textBlock([]string{""}, iw))
	}
	if len(m.vms) == 0 && m.listErr == nil {
		head = append(head, textBlock(paneLines("No Tart VMs yet — create one with tart clone", iw-2, styled(theme.Muted, false)), iw))
	}
	avail := max(h-2-blocksHeight(head), 1)
	list := listBlock(&m.vmList, len(m.vms), avail, iw, "vm", func(i int) string {
		return m.vmRow(i, tw-1)
	})
	badge := paint(fmt.Sprint(len(m.vms)), theme.Sub, nil, false)
	return box("Machines", badge, vstack(append(head, list)...), w, h, m.focus == focusList)
}

// vmRow is one row of the VM list, w cells wide: the state, the name, the vCPUs
// and the memory.
func (m *Model) vmRow(i, w int) string {
	v := m.vms[i]
	cpu, mem := "-", "-"
	if v.CPUs > 0 && v.MemBytes > 0 {
		cpu, mem = fmt.Sprintf("%dc", v.CPUs), gibText(v.MemBytes)
	}
	sel := i == m.vmList.cursor
	nameW := max(w-13, 1)
	return rowBtn(w, sel, func(bg color.Color) []string {
		nameStyle := theme.Sub
		if sel {
			nameStyle = theme.Text
		}
		return []string{
			stateDotBg(v.State, bg), paint(" ", theme.Text, bg, false),
			paint(fmt.Sprintf("%-*s", nameW, truncate(v.Name, nameW)), nameStyle, bg, sel),
			paint(fmt.Sprintf(" %3s %5s", cpu, mem), theme.Dim, bg, false),
		}
	})
}

// detailPane is the selected VM's card in a bordered pane of w x h: its spec,
// its host usage and action bar, then its activity. A prompt or a busy line
// replaces the body.
func (m *Model) detailPane(w, h int) Block {
	iw := w - 2
	tw := iw - 2 // text, one column in and one column short of the right border
	focused := m.focus == focusDetail
	var head []Block
	if m.listErr != nil {
		head = append(head, errBlock(m.listErr, iw), textBlock([]string{""}, iw))
	}
	if m.cur.Name == "" {
		if m.listErr == nil {
			head = append(head, textBlock(paneLines("Nothing to show. Create a VM with tart clone, then press r.", tw, styled(theme.Muted, false)), iw))
		}
		return box("", "", vstack(head...), w, h, focused)
	}
	badge := stateDotBg(m.cur.State, nil) + paint(" "+m.cur.State, stateColor(m.cur.State), nil, true)

	switch m.mode {
	case dPrompt:
		return box(m.cur.Name, badge, vstack(append(head, m.promptBody(iw, tw, h-2-blocksHeight(head))...)...), w, h, focused)

	case dBusy:
		for i, l := range wrap(m.busyTitle, tw-2) {
			lead := "   "
			if i == 0 {
				lead = " " + paint(m.spin.View(), theme.Brand, nil, false) + " "
			}
			head = append(head, textBlock([]string{lead + paint(l, theme.Text, nil, true)}, iw))
		}
		// The last few progress lines, dimmed, under the spinner.
		for _, l := range m.live[max(len(m.live)-3, 0):] {
			head = append(head, textBlock(paneLines(l, tw, styled(theme.Dim, false)), iw))
		}
		return box(m.cur.Name, badge, vstack(head...), w, h, focused)
	}

	head = append(head, textBlock(paneLines(m.specLine(), tw, styled(theme.Dim, false)), iw))
	head = append(head, m.usageBlocks(iw)...)
	head = append(head, textBlock([]string{""}, iw))
	parts := append(head, m.actionBar(iw, !m.wide(), focused))
	if rest := h - 2 - blocksHeight(parts); rest >= 2 {
		parts = append(parts, textBlock([]string{""}, iw))
		act := vstack(m.activity(iw, rest-1)...)
		parts = append(parts, areaBlock(act, target{kind: "area", key: "activity"}))
	}
	return box(m.cur.Name, badge, vstack(parts...), w, h, focused)
}

// promptBody is a prompt's breadcrumb, warnings, question and options, in room
// lines. The options come first: all of them, or as many as the list fits with
// its cursor among them. The breadcrumb and the question always show. The
// warnings take what is left, and when some are cut, one "… N more lines" line
// stands in for them.
func (m Model) promptBody(iw, tw, room int) []Block {
	var crumb, warn, question []string
	crumb = append(paneLines(m.cur.Name+" › "+m.ch.flow+" › "+m.ch.step, tw, styled(theme.Sub, false)), "")
	for _, wn := range m.warns {
		warn = append(warn, paneLines(wn, tw, styled(theme.Warn, false))...)
	}
	// The title's last line is the question; the lines before it are warnings.
	lines := strings.Split(m.ch.title, "\n")
	for i, l := range lines {
		if i == len(lines)-1 {
			question = append(paneLines(l, tw, styled(theme.Text, true)), "")
		} else {
			warn = append(warn, paneLines(l, tw, styled(theme.Warn, false))...)
		}
	}

	rest := room - len(crumb) - len(question)
	optH := 1 // yes and no share one line of pill buttons
	if !m.ch.yesNo() {
		optH = min(len(m.ch.opts), max(rest, 1))
	}
	warnRoom := rest - optH
	if len(warn) > warnRoom {
		if warnRoom < 1 && optH > 1 {
			// The marker needs a line, and the options give one up.
			optH--
			warnRoom = rest - optH
		}
		if warnRoom >= 1 {
			keep := warnRoom - 1
			cut := len(warn) - keep
			warn = append(warn[:keep:keep], " "+paint(fmt.Sprintf("… %d more lines", cut), theme.Faint, nil, false))
		} else {
			warn = nil
		}
	}

	var out []Block
	for _, l := range append(append(crumb, warn...), question...) {
		out = append(out, textBlock([]string{l}, iw))
	}
	var body Block
	if m.ch.yesNo() {
		body = hstack(blank(1, 1),
			hitBlock(pillBtn(m.ch.opts[0].label, m.ch.list.cursor == 0), target{kind: "opt", index: 0}),
			blank(2, 1),
			hitBlock(pillBtn(m.ch.opts[1].label, m.ch.list.cursor == 1), target{kind: "opt", index: 1}))
	} else {
		body = listBlock(&m.ch.list, len(m.ch.opts), optH, iw, "opt", func(i int) string {
			return m.optRow(i, tw)
		})
	}
	return append(out, body)
}

// optRow is one option of a prompt's list: its label, and its tag dimmed after it.
func (m *Model) optRow(i, w int) string {
	o := m.ch.opts[i]
	sel := i == m.ch.list.cursor
	return rowBtn(w, sel, func(bg color.Color) []string {
		parts := []string{paint(" "+o.label, theme.Text, bg, sel)}
		if o.tag != "" {
			parts = append(parts, paint(" "+o.tag, theme.Dim, bg, false))
		}
		return parts
	})
}

// specLine is the VM's size, last profile and display mode, when known:
// "2 vCPU · 4.0 GiB · profile small · headless".
func (m Model) specLine() string {
	var parts []string
	if m.cur.CPUs > 0 && m.cur.MemBytes > 0 {
		parts = append(parts, fmt.Sprintf("%d vCPU · %.1f GiB", m.cur.CPUs, gibf(m.cur.MemBytes)))
	}
	s := m.settings[m.cur.Name]
	if m.cur.CPUs == 0 || m.cur.MemBytes == 0 {
		parts = append([]string{"size unknown"}, parts...)
	}
	if s.profile != "" {
		parts = append(parts, "profile "+s.profile)
	}
	if s.mode != "" {
		parts = append(parts, s.mode)
	}
	return strings.Join(parts, " · ")
}

// usageBlocks are a running VM's host CPU and memory gauges, each as a share of
// the VM's own size. Nothing is drawn for a VM that is not running. While the
// usage is unknown the values read "—" and the gauges are empty.
func (m Model) usageBlocks(iw int) []Block {
	if m.cur.State != "running" {
		return nil
	}
	u, ok := m.usage[m.cur.Name]
	cpuVal, rssVal := "—", "—"
	var cpuUsed, cpuTotal, rssUsed, rssTotal float64
	if ok {
		cpuVal = fmt.Sprintf("%.1f%%", u.cpu)
		rssVal = fmt.Sprintf("%.1f GiB", gibf(u.rss))
		cpuUsed = u.cpu
		rssUsed = gibf(u.rss)
		if m.cur.CPUs > 0 {
			cpuTotal = 100 * float64(m.cur.CPUs)
		}
		rssTotal = gibf(m.cur.MemBytes)
	}
	cpuLine := " " + paint(fmt.Sprintf("%-9s", "host CPU"), theme.Dim, nil, false) +
		gauge(cpuUsed, cpuTotal, 12) + "  " + paint(cpuVal, theme.Text, nil, false)
	rssLine := " " + paint(fmt.Sprintf("%-9s", "host RSS"), theme.Dim, nil, false) +
		gauge(rssUsed, rssTotal, 12) + "  " + paint(rssVal, theme.Text, nil, false)
	return []Block{textBlock([]string{cpuLine, rssLine}, iw)}
}

// actionBar is the action buttons. Wide, they sit in rows that wrap when the
// detail is narrow. On a phone each is a full-width row. The selected button is
// filled when the detail has the focus.
func (m Model) actionBar(w int, stacked, focused bool) Block {
	button := func(i int) (fg, bg color.Color, bold bool) {
		a := m.actions[i]
		if focused && i == m.actCursor {
			return theme.OnAccent, actionColor(a), true
		}
		return actionColor(a), theme.BtnBg, false
	}
	if stacked {
		var rows []Block
		for i, a := range m.actions {
			fg, bg, bold := button(i)
			b := textBlock([]string{fillRow([]string{paint(" ■ "+a, fg, bg, bold)}, w, bg)}, w)
			b.hits = []hit{{0, 0, w, 1, target{kind: "action", index: i}}}
			rows = append(rows, b)
		}
		return vstack(rows...)
	}
	var rows []Block
	var row []Block
	used := 0
	flush := func() {
		if len(row) > 0 {
			rows = append(rows, hstack(row...))
		}
		row, used = nil, 0
	}
	for i, a := range m.actions {
		fg, bg, bold := button(i)
		b := hitBlock(paint(" ■ "+a+" ", fg, bg, bold), target{kind: "action", index: i})
		if len(row) > 0 && used+2+b.w > w-1 {
			flush()
		}
		if len(row) == 0 {
			row = append(row, blank(1, 1))
			used = 1
		} else {
			row = append(row, blank(2, 1))
			used += 2
		}
		row = append(row, b)
		used += b.w
	}
	flush()
	return vstack(rows...)
}

// activity is the activity section in h lines: a rule, then the VM's notes,
// wrapped, newest last. When they do not fit, the log shows its newest lines,
// or the lines the wheel has scrolled to (m.actOff), with "… N earlier" and
// "… N newer" saying how many lines are out of view.
func (m *Model) activity(iw, h int) []Block {
	if h < 1 {
		return nil
	}
	rule := " ─ activity "
	fill := max(iw-ansi.StringWidth(rule)-1, 0) // one column of margin at the right
	out := []Block{textBlock([]string{
		paint(rule, theme.Faint, nil, false) + paint(strings.Repeat("─", fill), theme.Border, nil, false),
	}, iw)}
	h--
	if h == 0 {
		return out
	}
	var lines []string
	if m.notesVM == m.cur.Name {
		for _, n := range m.notes {
			lines = append(lines, paneLines("• "+n, iw-2, styled(theme.Warn, false))...)
		}
	}
	lines, m.actOff = logTail(lines, h, m.actOff)
	for _, l := range lines {
		out = append(out, textBlock([]string{l}, iw))
	}
	return out
}

// logTail is the h lines of a log that show it scrolled up by off lines from its
// newest; off 0 shows the newest. When the log is longer than h, the first line
// is a marker that counts the lines out of view: "… N earlier" above, and
// "… N newer" when scrolled up. The offset is clamped so the log fills the rows
// below the marker. It returns the lines and the offset it used.
func logTail(lines []string, h, off int) ([]string, int) {
	if len(lines) <= h {
		return lines, 0
	}
	if h == 1 {
		return lines[len(lines)-1:], 0 // one row: the newest line
	}
	off = min(max(off, 0), len(lines)-(h-1))
	end := len(lines) - off
	start := end - (h - 1)
	var text string
	switch {
	case start > 0 && off > 0:
		text = fmt.Sprintf("… %d earlier, %d newer", start, off)
	case start > 0:
		text = fmt.Sprintf("… %d earlier", start)
	default:
		text = fmt.Sprintf("… %d newer", off)
	}
	marker := " " + paint(text, theme.Faint, nil, false)
	return append([]string{marker}, lines[start:end]...), off
}
