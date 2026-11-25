package tui

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
)

func rowsOf(e editor, width int) []string {
	l := layoutText(e.buf, width)
	var out []string
	for _, r := range l.rows {
		out = append(out, string(e.buf[r.start:r.end]))
	}
	return out
}

func TestLayoutWrapsWideRunesWithinWidth(t *testing.T) {
	// 幅 10 なら文字は 9 桁まで。全角 4 字（8 桁）の次の全角は入らず次の行へ送る
	e := newEditor("あいうえおかきくけこ")
	got := rowsOf(e, 10)
	want := []string{"あいうえ", "おかきく", "けこ"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("rows = %q, want %q", got, want)
	}
	for _, r := range got {
		if w := lipgloss.Width(r); w > 9 {
			t.Errorf("%q は %d 桁ある", r, w)
		}
	}
}

func TestLayoutKeepsNewlinesAndMixedWidth(t *testing.T) {
	e := newEditor("abc あい\n\nxyz")
	got := rowsOf(e, 8)
	want := []string{"abc あ", "い", "", "xyz"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("rows = %q, want %q", got, want)
	}
}

func TestCursorPositionAcrossWrapAndNewline(t *testing.T) {
	e := newEditor("あいうえおか\nx")
	l := layoutText(e.buf, 10) // "あいうえ" | "おか" | "x"
	cases := []struct{ pos, row, col int }{
		{0, 0, 0},
		{3, 0, 6},
		{4, 1, 0}, // 折り返した行の先頭は次の行に出す
		{6, 1, 4}, // 改行の手前（行末）
		{7, 2, 0},
		{8, 2, 1}, // 末尾
	}
	for _, c := range cases {
		row, col := l.cursor(c.pos)
		if row != c.row || col != c.col {
			t.Errorf("cursor(%d) = (%d,%d), want (%d,%d)", c.pos, row, col, c.row, c.col)
		}
	}
}

func TestInsertNormalizesPastedText(t *testing.T) {
	e := newEditor("")
	e.insert([]rune("1 行目\r\n2 行目\r3\t行目\x07"))
	if got, want := e.String(), "1 行目\n2 行目\n3 行目"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if e.pos != len(e.buf) {
		t.Fatalf("pos = %d, want 末尾 %d", e.pos, len(e.buf))
	}
}

func TestEditInTheMiddle(t *testing.T) {
	e := newEditor("あいう")
	e.left()
	e.left()
	e.insert([]rune("X"))
	e.backspace()
	e.backspace()
	if got := e.String(); got != "いう" {
		t.Fatalf("got %q", got)
	}
	e.right()
	e.right()
	e.right() // 末尾より先へは動かない
	if e.pos != 2 {
		t.Fatalf("pos = %d", e.pos)
	}
	e.clear()
	if e.String() != "" || e.pos != 0 {
		t.Fatalf("clear 後 = %q pos %d", e.String(), e.pos)
	}
}

func TestVerticalMoveKeepsColumn(t *testing.T) {
	e := newEditor("abcdef\nxy\nあいう")
	w := 20
	e.vertical(w, -1) // 末尾（3 行目 6 桁）から 2 行目へ。2 行目は 2 桁しかないので行末
	if got := string(e.buf[:e.pos]); got != "abcdef\nxy" {
		t.Fatalf("上へ: 前にある文 = %q", got)
	}
	e.vertical(w, -1)
	if got := string(e.buf[:e.pos]); got != "ab" {
		t.Fatalf("さらに上へ: 前にある文 = %q", got)
	}
	e.vertical(w, -1) // 1 行目より上へは動かない
	if e.pos != 2 {
		t.Fatalf("pos = %d", e.pos)
	}
	e.vertical(w, 3)
	if e.pos != 2 {
		t.Fatalf("範囲外へは動かない: pos = %d", e.pos)
	}
	e.vertical(w, 1)
	e.vertical(w, 1) // 3 行目の 2 桁目は「あ」の後ろ
	if got := string(e.buf[:e.pos]); got != "abcdef\nxy\nあ" {
		t.Fatalf("下へ: 前にある文 = %q", got)
	}
}

func TestVerticalMoveStaysOnWrappedRow(t *testing.T) {
	// 折り返した行の行末へ動いても、次の行の先頭に飛ばない
	e := newEditor("あいうえおか\nabcdefghij")
	w := 10                // "あいうえ" | "おか" | "abcdefghi" | "j"
	e.pos = len(e.buf) - 2 // "abcdefghi" の i の位置（8 桁目）
	e.vertical(w, -2)
	row, _ := layoutText(e.buf, w).cursor(e.pos)
	if row != 0 {
		t.Fatalf("row = %d, pos = %d", row, e.pos)
	}
	if got := string(e.buf[:e.pos]); got != "あいう" {
		t.Fatalf("前にある文 = %q", got)
	}
}

func TestViewShowsCursorRowWhenLong(t *testing.T) {
	e := newEditor(strings.Repeat("あ", 500))
	lines, from, total := e.view(20, 4)
	if len(lines) != 4 {
		t.Fatalf("lines = %d", len(lines))
	}
	if from+len(lines) != total {
		t.Fatalf("末尾にカーソルがあるのに最後の行が出ていない: from %d total %d", from, total)
	}
	if row, col := e.cursorCell(20, 4); row != len(lines)-1 || col != lipgloss.Width(lines[len(lines)-1]) {
		t.Fatalf("カーソル = %d 行 %d 桁、最後の行 %q の末尾に無い", row, col, lines[len(lines)-1])
	}
	for _, l := range lines {
		if w := lipgloss.Width(l); w > 20 {
			t.Errorf("%q は %d 桁ある", l, w)
		}
	}

	e.pos = 0
	lines, from, _ = e.view(20, 4)
	if from != 0 {
		t.Fatalf("先頭にカーソルがあるのに from = %d", from)
	}
	if strings.Contains(strings.Join(lines, ""), "█") {
		t.Fatalf("偽のカーソルを描いた: %q", lines)
	}
	if row, col := e.cursorCell(20, 4); row != 0 || col != 0 {
		t.Fatalf("先頭のカーソル = %d 行 %d 桁", row, col)
	}
}
