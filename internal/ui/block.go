package ui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// target is what a click does. Kind "vm", "action" or "opt" selects the row
// with that index in its list; kind "key" presses key.
type target struct {
	kind  string
	index int
	key   string
}

// hit is a clickable rectangle, half-open, relative to its block.
type hit struct {
	x0, y0, x1, y1 int
	t              target
}

// Block is text of exactly w x h cells with its click targets. Every component
// returns one, and layout composes them with vstack, hstack and box, which move
// the hits along with the text. No code outside this file offsets a hit.
type Block struct {
	lines []string
	w, h  int
	hits  []hit
}

// fitLine cuts s to w cells, or pads it with spaces to w.
func fitLine(s string, w int) string {
	w = max(w, 0)
	if ansi.StringWidth(s) > w {
		s = ansi.Truncate(s, w, "")
		if strings.Contains(s, "\x1b") {
			// A cut can leave a style open, which would colour the padding.
			s += ansi.ResetStyle
		}
	}
	if pad := w - ansi.StringWidth(s); pad > 0 {
		s += strings.Repeat(" ", pad)
	}
	return s
}

// textBlock is the lines, each cut or padded to w cells.
func textBlock(lines []string, w int) Block {
	b := Block{w: w, h: len(lines)}
	for _, l := range lines {
		b.lines = append(b.lines, fitLine(l, w))
	}
	return b
}

// blank is w x h empty cells.
func blank(w, h int) Block {
	return textBlock(make([]string, h), w)
}

// hitBlock is a one-line button: s, clickable as t.
func hitBlock(s string, t target) Block {
	w := ansi.StringWidth(s)
	b := textBlock([]string{s}, w)
	b.hits = []hit{{0, 0, w, 1, t}}
	return b
}

// areaBlock is b with t over all of it, for a scroll area the wheel can act on.
// The area goes under b's own hits, so a hit inside b still wins.
func areaBlock(b Block, t target) Block {
	b.hits = append([]hit{{0, 0, b.w, b.h, t}}, b.hits...)
	return b
}

// fit cuts or pads b to exactly w x h. Hits outside the new size are dropped,
// and hits that run past its edge are clipped, so a click never lands outside
// what is drawn.
func fit(b Block, w, h int) Block {
	out := Block{w: w, h: h}
	for y := 0; y < h; y++ {
		l := ""
		if y < len(b.lines) {
			l = b.lines[y]
		}
		out.lines = append(out.lines, fitLine(l, w))
	}
	for _, ht := range b.hits {
		ht.x0, ht.y0 = max(ht.x0, 0), max(ht.y0, 0)
		ht.x1, ht.y1 = min(ht.x1, w), min(ht.y1, h)
		if ht.x0 < ht.x1 && ht.y0 < ht.y1 {
			out.hits = append(out.hits, ht)
		}
	}
	return out
}

// vstack stacks blocks top to bottom. They are all as wide as the widest.
func vstack(bs ...Block) Block {
	w := 0
	for _, b := range bs {
		w = max(w, b.w)
	}
	out := Block{w: w}
	for _, b := range bs {
		b = fit(b, w, b.h)
		for _, ht := range b.hits {
			ht.y0 += out.h
			ht.y1 += out.h
			out.hits = append(out.hits, ht)
		}
		out.lines = append(out.lines, b.lines...)
		out.h += b.h
	}
	return out
}

// hstack puts blocks side by side. They are all as tall as the tallest.
func hstack(bs ...Block) Block {
	h := 0
	for _, b := range bs {
		h = max(h, b.h)
	}
	out := Block{h: h, lines: make([]string, h)}
	for _, b := range bs {
		b = fit(b, b.w, h)
		for _, ht := range b.hits {
			ht.x0 += out.w
			ht.x1 += out.w
			out.hits = append(out.hits, ht)
		}
		for y := range out.lines {
			out.lines[y] += b.lines[y]
		}
		out.w += b.w
	}
	return out
}

// box frames inner in a rounded border of w x h, with the title in the top
// border, and badge (already styled) at the top border's right end. The inner
// block is fitted to the space inside the border, and its hits move one cell in
// on each axis.
func box(title, badge string, inner Block, w, h int, focused bool) Block {
	edgeColor, titleColor := theme.Border, theme.Dim
	if focused {
		edgeColor, titleColor = theme.BorderFocus, theme.BorderFocus
	}
	edge := func(s string) string { return paint(s, edgeColor, nil, false) }
	iw := w - 2

	bd := ""
	if badge != "" {
		bd = " " + badge + " "
	}
	bw := ansi.StringWidth(bd)
	t := ""
	if title != "" && iw-bw-4 >= 1 {
		t = " " + truncate(title, iw-bw-4) + " "
	}
	fill := max(iw-2-ansi.StringWidth(t)-bw, 0)

	body := fit(inner, iw, h-2)
	out := Block{w: w, h: h}
	out.lines = append(out.lines, edge("╭─")+paint(t, titleColor, nil, true)+edge(strings.Repeat("─", fill))+bd+edge("─╮"))
	for _, l := range body.lines {
		out.lines = append(out.lines, edge("│")+l+edge("│"))
	}
	out.lines = append(out.lines, edge("╰"+strings.Repeat("─", iw)+"╯"))
	for _, ht := range body.hits {
		ht.x0++
		ht.x1++
		ht.y0++
		ht.y1++
		out.hits = append(out.hits, ht)
	}
	return out
}

// String is the block's text, one line per row.
func (b Block) String() string {
	return strings.Join(b.lines, "\n")
}

// hitAt returns the target under cell (x, y). When hits overlap, the one added
// last wins.
func (b Block) hitAt(x, y int) (target, bool) {
	for i := len(b.hits) - 1; i >= 0; i-- {
		ht := b.hits[i]
		if x >= ht.x0 && x < ht.x1 && y >= ht.y0 && y < ht.y1 {
			return ht.t, true
		}
	}
	return target{}, false
}

// find returns the hit for t, if the block has one.
func (b Block) find(t target) (hit, bool) {
	for _, ht := range b.hits {
		if ht.t == t {
			return ht, true
		}
	}
	return hit{}, false
}

// wrap breaks s into lines of at most w cells, at spaces where it can and
// inside words that are longer than w. Newlines in s start new lines.
func wrap(s string, w int) []string {
	w = max(w, 1)
	var out []string
	for _, para := range strings.Split(s, "\n") {
		text := ansi.Hardwrap(ansi.Wrap(para, w, ""), w, true)
		out = append(out, strings.Split(text, "\n")...)
	}
	return out
}

// truncate cuts s to n runes, ending with … when it cuts.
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
