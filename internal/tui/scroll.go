package tui

import (
	"fmt"
	"strings"
)

// 詳細のスクロール。
// 詳細の行は区画ごとの xxxDetail が作り、window で m.scroll から切り出す。
// 描くときとキーを受けるときで詳細の大きさがずれると、G で末尾に届かなくなるので、大きさは detailSize だけで決める

// detailSize は今の並べ方で、詳細を描く幅と高さを返す。ok が false なら詳細はどこにも出ていない
// （1 列のふだんの画面で、高さが足りず詳細の区画を出さないとき）
func (m Model) detailSize() (w, h int, ok bool) {
	bodyH := m.columnBodyHeight()
	switch m.layoutKind() {
	case layoutWide:
		leftW := max(44, m.width*45/100)
		return m.width - leftW - 3, bodyH - 2, true
	case layoutColumn:
		if m.open {
			return m.width - 3, bodyH - 2, true
		}
		if !m.columnDetailShown() {
			return 0, 0, false
		}
		return m.width - 3, columnDetailHeight(bodyH) - 2, true
	}
	// タブには枠が無いので、詳細の下の 1 行を位置の知らせに使う
	leftW := max(24, m.width*38/100)
	rightW := max(20, m.width-leftW-3)
	return rightW - 1, max(1, bodyH-1), true
}

// columnDetailHeight は 1 列のふだんの画面で、本体 h 行のうち詳細の区画（枠を含む）に回す行数
func columnDetailHeight(h int) int {
	return max(8, h*columnDetailShare/10)
}

// detailOpen は 1 列で詳細を列いっぱいに開いているかを返す。
// 開いたまま端末が低くなってタブに落ちたときは、一覧が出ているので開いていないものとして扱う
func (m Model) detailOpen() bool {
	return m.layoutKind() == layoutColumn && m.open
}

// detailRange は詳細のうち出している行の範囲（first から last の手前まで）と、詳細の全行数を返す
func (m Model) detailRange() (first, last, total int) {
	w, h, ok := m.detailSize()
	if !ok {
		return 0, 0, 0
	}
	whole := m
	whole.scroll = 0
	total = len(strings.Split(whole.paneDetail(m.focus, w, 1<<30), "\n"))
	first = scrollStart(m.scroll, total, h)
	return first, min(total, first+h), total
}

// scrollStart は全 total 行を h 行ずつ出すときの、先頭の行。末尾を越えて下げないよう、最後の h 行で止める
func scrollStart(scroll, total, h int) int {
	return max(0, min(scroll, total-h))
}

// detailNote は詳細が収まらないときに、見出しに添える位置（「1〜10 / 25 行」）。収まっていれば空
func (m Model) detailNote() string {
	first, last, total := m.detailRange()
	if first == 0 && last >= total {
		return ""
	}
	return fmt.Sprintf("%d〜%d / %d 行", first+1, last, total)
}

// scrollDetail は詳細を delta 行だけ動かす。末尾より下と先頭より上には動かない。
// 読み直しで本文が短くなったときに、押しても動かないキーが出ないよう、今の位置も先に収める
func (m Model) scrollDetail(delta int) Model {
	_, h, ok := m.detailSize()
	if !ok {
		return m
	}
	_, _, total := m.detailRange()
	end := max(0, total-h)
	m.scroll = max(0, min(end, min(m.scroll, end)+delta))
	return m
}

// halfPage は ctrl+d / ctrl+u / PgDn / PgUp で動かす行数（詳細の高さの半分）
func (m Model) halfPage() int {
	_, h, _ := m.detailSize()
	return max(1, h/2)
}

// updateScroll は詳細を動かすキーを受ける。動かすキーでなければ handled を false で返す。
//
//   - どの並べ方でも: J / K で 5 行、ctrl+d / ctrl+u と PgDn / PgUp で半画面
//   - 1 列で詳細を列いっぱいに開いているときだけ: j / k と ↓ / ↑ で 1 行、g / G で先頭 / 末尾
//     （ふだんの画面の j / k と ↑ ↓ は一覧を動かす）
func (m Model) updateScroll(key string) (Model, bool) {
	switch key {
	case "J":
		return m.scrollDetail(5), true
	case "K":
		return m.scrollDetail(-5), true
	case "ctrl+d", "pgdown":
		return m.scrollDetail(m.halfPage()), true
	case "ctrl+u", "pgup":
		return m.scrollDetail(-m.halfPage()), true
	}
	if !m.detailOpen() {
		return m, false
	}
	switch key {
	case "j", "down":
		return m.scrollDetail(1), true
	case "k", "up":
		return m.scrollDetail(-1), true
	case "g", "home":
		m.scroll = 0
		return m, true
	case "G", "end":
		return m.scrollDetail(1 << 30), true
	}
	return m, false
}
