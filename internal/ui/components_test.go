package ui

import (
	"strings"
	"testing"
)

func TestListRowsFitWithoutScrollingWhenTheyFit(t *testing.T) {
	var l listView
	from, to := l.rows(5, 5)
	if from != 0 || to != 5 || l.offset != 0 {
		t.Errorf("rows(5, 5) = %d, %d (offset %d), want 0, 5", from, to, l.offset)
	}
}

func TestListRowsKeepTheCursorDrawn(t *testing.T) {
	var l listView
	l.cursor = 14
	from, to := l.rows(15, 12)
	// One line goes to "↑ 4 more", the rest to rows 4 to 14.
	if from != 4 || to != 15 || l.offset != 4 {
		t.Errorf("rows(15, 12) with cursor 14 = %d, %d (offset %d), want 4, 15", from, to, l.offset)
	}
}

func TestListRowsDoNotJumpWhenTheCursorMovesWithinView(t *testing.T) {
	l := listView{cursor: 14}
	l.rows(15, 12) // offset 4
	l.cursor = 5   // still drawn: the window must stay put
	if from, _ := l.rows(15, 12); from != 4 {
		t.Errorf("window jumped to %d, want 4", from)
	}
	l.cursor = 3 // above the window: it scrolls up to show it
	if from, _ := l.rows(15, 12); from != 3 {
		t.Errorf("window at %d, want 3 with the cursor on top", from)
	}
}

func TestListRowsPullBackWhenTheBottomIsEmpty(t *testing.T) {
	l := listView{cursor: 14, offset: 9} // a stale offset that leaves rows empty
	from, to := l.rows(15, 12)
	if from != 4 || to != 15 {
		t.Errorf("rows = %d, %d, want 4, 15 so the last row is at the bottom", from, to)
	}
}

// TestListRowsAlwaysFillTheLines walks the cursor down and back up over many
// sizes. The cursor's row must always be drawn, and the drawn block must take
// exactly min(n, h) lines: items plus the "↑" and "↓" lines, never more than h.
func TestListRowsAlwaysFillTheLines(t *testing.T) {
	for n := 1; n <= 30; n++ {
		for h := 1; h <= 12; h++ {
			var l listView
			check := func() {
				b := listBlock(&l, n, h, 10, "vm", func(i int) string { return "row" })
				if _, ok := b.find(target{kind: "vm", index: l.cursor}); !ok {
					t.Fatalf("n=%d h=%d cursor=%d: cursor row not drawn", n, h, l.cursor)
				}
				if want := min(n, h); b.h != want {
					t.Fatalf("n=%d h=%d cursor=%d: uses %d lines, want %d", n, h, l.cursor, b.h, want)
				}
			}
			for c := 0; c < n; c++ {
				l.cursor = c
				check()
			}
			for c := n - 1; c >= 0; c-- {
				l.cursor = c
				check()
			}
		}
	}
}

// TestListBlockTwoLinesShowsTheSideHidingMore keeps the cursor row and one
// indicator when only two lines are left: the side with more items hidden.
func TestListBlockTwoLinesShowsTheSideHidingMore(t *testing.T) {
	row := func(i int) string { return "row" }
	// Cursor 2 hides 2 above and 12 below; cursor 12 hides 12 above and 2 below.
	for _, tc := range []struct {
		cursor      int
		want, other string
	}{
		{2, "↓ 12 more", "↑"},
		{12, "↑ 12 more", "↓"},
	} {
		l := listView{cursor: tc.cursor}
		got := listBlock(&l, 15, 2, 10, "vm", row).String()
		if !strings.Contains(got, tc.want) || strings.Contains(got, tc.other) {
			t.Errorf("cursor %d of 15 at h=2: want only %q, got:\n%s", tc.cursor, tc.want, got)
		}
	}
}
