package ui

import (
	"reflect"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
)

var (
	tA = target{kind: "vm", index: 0}
	tB = target{kind: "vm", index: 1}
)

func TestTextBlockPadsAndCuts(t *testing.T) {
	b := textBlock([]string{"abcdef", "ab"}, 4)
	if b.w != 4 || b.h != 2 {
		t.Fatalf("size %dx%d, want 4x2", b.w, b.h)
	}
	if got := b.String(); got != "abcd\nab  " {
		t.Errorf("text = %q", got)
	}
}

func TestVStackShiftsHitsDown(t *testing.T) {
	a := textBlock([]string{"aa", "aa"}, 2)
	a.hits = []hit{{0, 0, 2, 1, tA}}
	b := textBlock([]string{"bb"}, 2)
	b.hits = []hit{{0, 0, 2, 1, tB}}

	s := vstack(a, b)
	if s.h != 3 || s.w != 2 {
		t.Fatalf("size %dx%d, want 2x3", s.w, s.h)
	}
	if got, ok := s.hitAt(0, 0); !ok || got != tA {
		t.Errorf("row 0 hit = %+v, %v; want %+v", got, ok, tA)
	}
	if got, ok := s.hitAt(1, 2); !ok || got != tB {
		t.Errorf("row 2 hit = %+v, %v; want %+v", got, ok, tB)
	}
	if _, ok := s.hitAt(0, 1); ok {
		t.Errorf("row 1 has no hit, but one was found")
	}
}

func TestHStackShiftsHitsRight(t *testing.T) {
	a := textBlock([]string{"aaa"}, 3)
	b := textBlock([]string{"bb", "bb"}, 2)
	b.hits = []hit{{0, 1, 2, 2, tB}}

	s := hstack(a, b)
	if s.w != 5 || s.h != 2 {
		t.Fatalf("size %dx%d, want 5x2", s.w, s.h)
	}
	if got := s.String(); got != "aaabb\n   bb" {
		t.Errorf("text = %q", got)
	}
	if got, ok := s.hitAt(3, 1); !ok || got != tB {
		t.Errorf("hit at (3,1) = %+v, %v; want %+v", got, ok, tB)
	}
	if _, ok := s.hitAt(2, 1); ok {
		t.Errorf("the first block has no hit, but (2,1) is hit")
	}
}

func TestStacksPadToCommonSize(t *testing.T) {
	v := vstack(textBlock([]string{"a"}, 1), textBlock([]string{"bbb"}, 3))
	if v.w != 3 || len(v.lines) != 2 || lipgloss.Width(v.lines[0]) != 3 {
		t.Errorf("vstack not padded to width 3: %q", v.lines)
	}
	h := hstack(textBlock([]string{"a"}, 1), textBlock([]string{"b", "c"}, 1))
	if h.h != 2 || h.String() != "ab\n c" {
		t.Errorf("hstack not padded to height 2: %q", h.String())
	}
}

func TestFitClipsAndDropsHits(t *testing.T) {
	b := textBlock([]string{"aaaaa", "aaaaa", "aaaaa"}, 5)
	b.hits = []hit{
		{0, 0, 5, 3, tA}, // runs past the right and bottom edges
		{4, 0, 5, 1, tB}, // lies outside a 3-wide block
	}

	f := fit(b, 3, 2)
	if f.w != 3 || f.h != 2 || len(f.lines) != 2 {
		t.Fatalf("size %dx%d with %d lines, want 3x2", f.w, f.h, len(f.lines))
	}
	if want := []hit{{0, 0, 3, 2, tA}}; !reflect.DeepEqual(f.hits, want) {
		t.Errorf("hits = %+v, want %+v", f.hits, want)
	}
}

func TestFitPadsShortBlocks(t *testing.T) {
	f := fit(textBlock([]string{"ab"}, 2), 4, 3)
	if got := f.String(); got != "ab  \n    \n    " {
		t.Errorf("text = %q", got)
	}
}

func TestBoxFramesAndShiftsInnerHits(t *testing.T) {
	inner := textBlock([]string{"abcd"}, 4)
	inner.hits = []hit{{0, 0, 4, 1, tA}}

	b := box("t", "", inner, 6, 3, true)
	if b.w != 6 || b.h != 3 {
		t.Fatalf("box is %dx%d, want 6x3", b.w, b.h)
	}
	if got := lipgloss.Width(b.lines[1]); got != 6 {
		t.Errorf("middle row is %d cells wide, want 6", got)
	}
	// The inner hit moves one cell in on each axis, so it covers the content
	// and never the border.
	if want := []hit{{1, 1, 5, 2, tA}}; !reflect.DeepEqual(b.hits, want) {
		t.Errorf("hits = %+v, want %+v", b.hits, want)
	}
	for _, p := range [][2]int{{0, 1}, {5, 1}, {2, 0}, {2, 2}} {
		if _, ok := b.hitAt(p[0], p[1]); ok {
			t.Errorf("border cell %v has a click target", p)
		}
	}
	if got, ok := b.hitAt(1, 1); !ok || got != tA {
		t.Errorf("content cell (1,1) = %+v, %v", got, ok)
	}
}

func TestBoxClipsHitsWiderThanTheInside(t *testing.T) {
	inner := textBlock([]string{"abcdefghij"}, 10)
	inner.hits = []hit{{0, 0, 10, 1, tA}}

	b := box("", "", inner, 6, 3, false)
	if want := []hit{{1, 1, 5, 2, tA}}; !reflect.DeepEqual(b.hits, want) {
		t.Errorf("hits = %+v, want %+v", b.hits, want)
	}
	if _, ok := b.hitAt(5, 1); ok {
		t.Errorf("the right border has a click target")
	}
}

func TestBoxTitleIsInTheTopBorder(t *testing.T) {
	b := box("Machines", "", blank(10, 1), 16, 3, false)
	top := b.lines[0]
	if lipgloss.Width(top) != 16 {
		t.Errorf("top border is %d cells, want 16: %q", lipgloss.Width(top), top)
	}
	if !strings.Contains(top, "Machines") {
		t.Errorf("title missing from top border: %q", top)
	}
}

func TestHitAtPrefersTheLastAdded(t *testing.T) {
	b := textBlock([]string{"aaaa"}, 4)
	b.hits = []hit{{0, 0, 4, 1, tA}, {1, 0, 3, 1, tB}}
	if got, _ := b.hitAt(2, 0); got != tB {
		t.Errorf("overlap resolved to %+v, want the later %+v", got, tB)
	}
	if got, _ := b.hitAt(0, 0); got != tA {
		t.Errorf("cell outside the later hit resolved to %+v, want %+v", got, tA)
	}
}

func TestFindReturnsTheHitForATarget(t *testing.T) {
	b := textBlock([]string{"aa", "bb"}, 2)
	b.hits = []hit{{0, 0, 2, 1, tA}, {0, 1, 2, 2, tB}}
	if ht, ok := b.find(tB); !ok || ht.y0 != 1 {
		t.Errorf("find(tB) = %+v, %v", ht, ok)
	}
	if _, ok := b.find(target{kind: "vm", index: 9}); ok {
		t.Errorf("find returned a hit for a target that is not there")
	}
}

func TestWrapBreaksAtSpacesAndInsideLongWords(t *testing.T) {
	cases := []struct {
		in   string
		w    int
		want []string
	}{
		{"alpha beta gamma", 6, []string{"alpha", "beta", "gamma"}},
		{"abcdefghij", 4, []string{"abcd", "efgh", "ij"}},
		{"", 5, []string{""}},
		{"a\nb", 5, []string{"a", "b"}},
	}
	for _, c := range cases {
		got := wrap(c.in, c.w)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("wrap(%q, %d) = %q, want %q", c.in, c.w, got, c.want)
		}
	}
}

func TestAreaBlockIsTheTargetUnderItsOwnHits(t *testing.T) {
	area := target{kind: "area", key: "activity"}
	b := areaBlock(blank(3, 2), area)
	if tg, ok := b.hitAt(2, 1); !ok || tg != area {
		t.Errorf("the area should cover the whole block, got %+v %v", tg, ok)
	}
	if _, ok := b.hitAt(3, 0); ok {
		t.Errorf("the area should not reach past the block")
	}

	own := hitBlock("ok", target{kind: "key", key: "a"})
	both := areaBlock(hstack(own, blank(2, 1)), area)
	if tg, _ := both.hitAt(0, 0); tg.kind != "key" {
		t.Errorf("a hit inside the block should win over the area, got %+v", tg)
	}
	if tg, _ := both.hitAt(3, 0); tg != area {
		t.Errorf("the rest of the area should be the area, got %+v", tg)
	}
}
