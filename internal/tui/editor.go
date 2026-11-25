package tui

import (
	"charm.land/lipgloss/v2"
)

// editor はコメントの入力欄。改行を含む文を持ち、画面幅で折り返して出す
type editor struct {
	buf []rune
	pos int // カーソルの位置（buf の添字。len(buf) なら末尾）
}

// newEditor は s を入れ、カーソルを末尾に置く
func newEditor(s string) editor {
	b := []rune(s)
	return editor{buf: b, pos: len(b)}
}

func (e editor) String() string { return string(e.buf) }

// insert はカーソルの位置に文字を入れる。貼り付けの \r\n・\r は \n に、タブは空白にし、ほかの制御文字は落とす
func (e *editor) insert(rs []rune) {
	var in []rune
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case r == '\r':
			if i+1 < len(rs) && rs[i+1] == '\n' {
				i++
			}
			in = append(in, '\n')
		case r == '\n':
			in = append(in, '\n')
		case r == '\t':
			in = append(in, ' ')
		case r < 0x20 || r == 0x7f:
		default:
			in = append(in, r)
		}
	}
	if len(in) == 0 {
		return
	}
	b := make([]rune, 0, len(e.buf)+len(in))
	b = append(b, e.buf[:e.pos]...)
	b = append(b, in...)
	b = append(b, e.buf[e.pos:]...)
	e.buf = b
	e.pos += len(in)
}

func (e *editor) backspace() {
	if e.pos == 0 {
		return
	}
	e.buf = append(append([]rune{}, e.buf[:e.pos-1]...), e.buf[e.pos:]...)
	e.pos--
}

func (e *editor) clear() { e.buf, e.pos = nil, 0 }

func (e *editor) left() {
	if e.pos > 0 {
		e.pos--
	}
}

func (e *editor) right() {
	if e.pos < len(e.buf) {
		e.pos++
	}
}

// vertical は折り返した表示の行で delta 行だけ上下に動く。桁はなるべく保つ
func (e *editor) vertical(width, delta int) {
	l := layoutText(e.buf, width)
	row, col := l.cursor(e.pos)
	to := row + delta
	if to < 0 || to >= len(l.rows) {
		return
	}
	e.pos = l.indexAt(to, col)
}

// textRow は折り返した 1 行。buf[start:end] を出す。改行で終わった行の end は改行の位置
type textRow struct{ start, end int }

type textLayout struct {
	buf   []rune
	rows  []textRow
	width int
}

func runeWidth(r rune) int { return lipgloss.Width(string(r)) }

// layoutText は buf を width 桁で折り返す。行末にカーソルを置く 1 桁を残すため、文字は width-1 桁までに収める。
// 全角文字が残りの桁に入らないときは次の行へ送る
func layoutText(buf []rune, width int) textLayout {
	limit := max(1, width-1)
	l := textLayout{buf: buf, width: width}
	start, w := 0, 0
	for i, r := range buf {
		if r == '\n' {
			l.rows = append(l.rows, textRow{start, i})
			start, w = i+1, 0
			continue
		}
		rw := runeWidth(r)
		if w > 0 && w+rw > limit {
			l.rows = append(l.rows, textRow{start, i})
			start, w = i, 0
		}
		w += rw
	}
	l.rows = append(l.rows, textRow{start, len(buf)})
	return l
}

// cursor は位置 pos が何行目の何桁目に出るかを返す
func (l textLayout) cursor(pos int) (row, col int) {
	for i, rw := range l.rows {
		if rw.start <= pos {
			row = i
		}
	}
	rw := l.rows[row]
	for i := rw.start; i < pos && i < rw.end; i++ {
		col += runeWidth(l.buf[i])
	}
	return row, col
}

// indexAt は row 行目で桁 col を超えない最も右の位置を返す。
// 折り返しで終わった行の end は次の行の先頭なので、その手前までにする
func (l textLayout) indexAt(row, col int) int {
	rw := l.rows[row]
	last := rw.end
	if row < len(l.rows)-1 && l.rows[row+1].start == rw.end {
		last = rw.end - 1
	}
	c := 0
	for i := rw.start; i < last; i++ {
		w := runeWidth(l.buf[i])
		if c+w > col {
			return i
		}
		c += w
	}
	return last
}

// window は折り返した行のうち、カーソルの行を含む最大 maxRows 行の範囲 [from, to) を返す
func (l textLayout) window(crow, maxRows int) (from, to int) {
	total := len(l.rows)
	maxRows = max(1, maxRows)
	from = max(0, min(crow-maxRows+1, total-maxRows))
	return from, min(total, from+maxRows)
}

// view は折り返した行のうち、カーソルの行を含む最大 maxRows 行を返す。
// カーソルは描かない（端末の本物のカーソルを cursorCell の位置に出す。IME の変換中の文字もそこに出る）。
// from は出した最初の行の番号、total は全体の行数
func (e editor) view(width, maxRows int) (lines []string, from, total int) {
	l := layoutText(e.buf, width)
	crow, _ := l.cursor(e.pos)
	from, to := l.window(crow, maxRows)
	for i := from; i < to; i++ {
		rw := l.rows[i]
		lines = append(lines, string(e.buf[rw.start:rw.end]))
	}
	return lines, from, len(l.rows)
}

// cursorCell は view で出した行の中で、カーソルが何行目（0 始まり）の何桁目に来るかを返す。
// 行末のカーソルは、layoutText が残した 1 桁に入る
func (e editor) cursorCell(width, maxRows int) (row, col int) {
	l := layoutText(e.buf, width)
	crow, ccol := l.cursor(e.pos)
	from, _ := l.window(crow, maxRows)
	return crow - from, ccol
}
