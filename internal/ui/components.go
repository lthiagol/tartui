package ui

import (
	"fmt"
	"image/color"
	"math"
	"strings"

	"charm.land/lipgloss/v2"

	"tartui/internal/manager"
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

// indent puts one column of space before each line.
func indent(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = " " + l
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

func stateDot(state string) string { return stateDotBg(state, nil) }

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
	segs := []string{paint(mark, theme.Focus, bg, false), paint(" ", theme.Text, bg, false)}
	return fillRow(append(segs, parts(bg)...), width, bg)
}

// pillBtn is a wide confirm button.
func pillBtn(label string, selected bool) string {
	if selected {
		return paint("   "+label+"   ", theme.OnAccent, theme.Focus, true)
	}
	return paint("   "+label+"   ", theme.Sub, theme.RowBg, false)
}

// bar draws used against capacity, with the values after it. Over capacity
// turns red. With an unknown capacity (0) there is no graph, only the values.
func bar(label string, used, capacity float64, usedText, capText string) string {
	const cells = 8
	lab := paint(fmt.Sprintf("%-7s", label), theme.Dim, nil, false)
	if capacity <= 0 {
		return lab + paint(usedText+"/"+capText, theme.Text, nil, false)
	}
	ratio := used / capacity
	filled := int(math.Round(math.Min(ratio, 1) * cells))
	col := theme.Focus
	switch {
	case ratio > 1:
		col = theme.Danger
	case ratio > 0.75:
		col = theme.Caution
	}
	graph := paint(strings.Repeat("█", filled), col, nil, false) +
		paint(strings.Repeat("░", cells-filled), theme.Track, nil, false)
	return lab + graph + " " + paint(usedText+"/"+capText, theme.Text, nil, false)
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

// statusPane is the wide layout's sidebar: every VM's size, then the totals of
// the running ones against the host.
func (m Model) statusPane(w, h int) Block {
	var b []string
	b = append(b, paint("  "+fmt.Sprintf("%-10s %3s %7s", "VM", "CPU", "MEM"), theme.Muted, nil, false))
	for _, v := range m.vms {
		cpu, memText := "-", "-"
		if v.CPUs > 0 {
			cpu = fmt.Sprint(v.CPUs)
			memText = manager.FormatBytes(v.MemBytes)
		}
		b = append(b, stateDot(v.State)+" "+
			paint(fmt.Sprintf("%-10s", truncate(v.Name, 10)), theme.Text, nil, false)+" "+
			paint(fmt.Sprintf("%3s", cpu), theme.Sub, nil, false)+" "+
			paint(fmt.Sprintf("%7s", memText), theme.Sub, nil, false))
	}
	if len(m.vms) == 0 {
		b = append(b, paint("none", theme.Muted, nil, false))
	}
	running, cpus, mem := m.totals()
	hostCPUs, hostMem := m.mgr.Host.CPUs(), m.mgr.Host.MemBytes()
	memCap := "unknown"
	if hostMem > 0 {
		memCap = gibText(hostMem)
	}
	b = append(b, "",
		stateDot("running")+paint(" running  ", theme.Muted, nil, false)+stateDot("suspended")+paint(" suspended", theme.Muted, nil, false),
		stateDot("stopped")+paint(" stopped", theme.Muted, nil, false),
		"",
		paint("Running VMs", theme.Focus, nil, true),
		paint(fmt.Sprintf("%d of %d", running, len(m.vms)), theme.Text, nil, false),
		"",
		bar("vCPU", float64(cpus), float64(hostCPUs),
			fmt.Sprint(cpus), manager.CPUTotal(hostCPUs)),
		bar("memory", gibf(mem), gibf(hostMem),
			gibText(mem), memCap),
	)
	return box("Status", textBlock(indent(b), w-2), w, h, false)
}

// footBtn is a footer button: the text shown and the key it presses.
type footBtn struct{ text, key string }

// footerButtons are the screen's footer buttons.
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

// footerBar is the keybar: one clickable button per footer key, on one row.
func (m Model) footerBar(w int) Block {
	parts := []Block{blank(1, 1)}
	for i, b := range m.footerButtons() {
		if i > 0 {
			parts = append(parts, blank(1, 1))
		}
		s := lipgloss.NewStyle().Foreground(theme.Sub).Background(theme.RowBg).Padding(0, 1).Render(b.text)
		parts = append(parts, hitBlock(s, target{kind: "key", key: b.key}))
	}
	return fit(hstack(parts...), w, 1)
}

// mainPane is the VM list, the action menu, a prompt or the spinner, in a
// bordered pane of w x h. Its list scrolls in the space the text above and
// below it leaves.
func (m *Model) mainPane(w, h int) Block {
	iw := w - 2  // inside the border
	tw := iw - 1 // text width, after one column of padding
	text := func(lines ...string) Block { return textBlock(lines, iw) }

	title := "Virtual machines"
	var head, tail []Block
	var list func(avail int) Block

	switch m.screen {
	case scrList:
		if m.listErr != nil {
			head = append(head, textBlock(paneLines("tart list failed: "+m.listErr.Error(), tw, styled(theme.Danger, false)), iw))
			head = append(head, text(""))
		}
		if len(m.vms) == 0 && m.listErr == nil {
			head = append(head, text(" "+paint("No local Tart virtual machines.", theme.Muted, nil, false)))
		}
		list = func(avail int) Block {
			return listBlock(&m.vmList, len(m.vms), avail, iw, "vm", func(i int) string {
				v := m.vms[i]
				cpu, mem := "-", "-"
				if v.CPUs > 0 {
					cpu = fmt.Sprintf("%d vCPU", v.CPUs)
					mem = manager.FormatBytes(v.MemBytes)
				}
				sel := i == m.vmList.cursor
				return rowBtn(tw-1, sel, func(bg color.Color) []string {
					nameStyle := theme.Sub
					if sel {
						nameStyle = theme.Text
					}
					return []string{
						stateDotBg(v.State, bg), paint(" ", theme.Text, bg, false),
						paint(fmt.Sprintf("%-12s", truncate(v.Name, 12)), nameStyle, bg, sel),
						paint(fmt.Sprintf("%-8s", cpu), theme.Dim, bg, false),
						paint(mem, theme.Dim, bg, false),
					}
				})
			})
		}

	case scrActions:
		title = m.cur.Name
		head = append(head, text(" "+pill(m.cur.State, stateColor(m.cur.State)), ""))
		list = func(avail int) Block {
			return listBlock(&m.actList, len(m.actions), avail, iw, "action", func(i int) string {
				a := m.actions[i]
				sel := i == m.actList.cursor
				return rowBtn(tw-1, sel, func(bg color.Color) []string {
					return []string{paint(a, actionColor(a), bg, sel)}
				})
			})
		}
		for _, n := range m.notes {
			tail = append(tail, text(append([]string{""}, paneLines("• "+n, tw, styled(theme.Warn, false))...)...))
		}

	case scrChoose:
		title = m.cur.Name
		lines := strings.Split(m.ch.title, "\n")
		for i, l := range lines {
			if i == len(lines)-1 {
				head = append(head, text(paneLines(l, tw, styled(theme.Text, true))...), text(""))
			} else {
				head = append(head, text(paneLines(l, tw, styled(theme.Warn, false))...))
			}
		}
		if m.ch.yesNo() {
			yesBtn := pillBtn(m.ch.opts[0].label, m.ch.list.cursor == 0)
			noBtn := pillBtn(m.ch.opts[1].label, m.ch.list.cursor == 1)
			// The buttons start one column in, after the padding.
			head = append(head, hstack(blank(1, 1),
				hitBlock(yesBtn, target{kind: "opt", index: 0}),
				blank(2, 1),
				hitBlock(noBtn, target{kind: "opt", index: 1})))
		} else {
			list = func(avail int) Block {
				return listBlock(&m.ch.list, len(m.ch.opts), avail, iw, "opt", func(i int) string {
					o := m.ch.opts[i]
					sel := i == m.ch.list.cursor
					return rowBtn(tw-1, sel, func(bg color.Color) []string {
						return []string{paint(o.label, theme.Text, bg, sel)}
					})
				})
			}
		}

	case scrBusy:
		title = m.cur.Name
		head = append(head, text(" "+paint(m.spin.View(), theme.Brand, nil, false)+" "+paint(m.busyTitle, theme.Text, nil, true)))
	}

	avail := max(h-2-blocksHeight(head)-blocksHeight(tail), 1)
	parts := head
	if list != nil {
		parts = append(parts, list(avail))
	}
	parts = append(parts, tail...)
	return box(title, vstack(parts...), w, h, true)
}
