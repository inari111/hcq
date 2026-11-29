package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
)

// 画面の並べ方
//
//	layoutWide    ダッシュボード。左に区画（エージェント・進行中・キュー・プラン）、右に詳細（幅 100 桁以上・高さ 30 行以上）
//	layoutColumn  1 列。区画と、一番下に選んでいる項目の詳細を縦に並べる。Enter で詳細を列いっぱいに開く
//	              （端末を左右に分けて左に置く使い方）
//	layoutTabs    区画をタブにして 1 つずつ、一覧と詳細の 2 列（高さが足りないとき）
type layoutKind int

const (
	layoutWide layoutKind = iota
	layoutColumn
	layoutTabs
)

// --layout の値
const (
	LayoutAuto   = "auto"
	LayoutWide   = "wide"
	LayoutColumn = "column"
)

// Layouts は --layout に指定できる値
func Layouts() []string { return []string{LayoutAuto, LayoutWide, LayoutColumn} }

// columnMinHeight を下回ると、1 列でも区画が収まらないのでタブの並びにする。
// 区画がいちばん多いとき（--plans の 4 区画）、枠と最初の 1 項目（進行中とプランは 2 行）で 14 行、ヘッダーが狭い幅で 3 行、最下行が 1 行
const columnMinHeight = 18

// columnDetailMinBody 以上の高さ（ヘッダーと最下行を除いた本体）があれば、1 列の一番下に詳細の区画を出す。
// 詳細に 4 割（8 行以上）、一覧の区画（--plans では 4 つ）に残り（15 行以上。区画ごとに見出しと 1 行、エージェントにいくらか）を回せる高さ
const columnDetailMinBody = 24

// columnDetailShare は 1 列で詳細の区画に回す高さの割合（10 分の）
const columnDetailShare = 4

// layoutKind は、指定（auto / wide / column）と端末の大きさから並べ方を決める。
//
//   - auto: 高さ 30 行未満ならタブ、幅 100 桁以上ならダッシュボード、それより狭ければ 1 列
//   - wide: 高さ 30 行未満ならタブ、それ以外はダッシュボード
//   - column: 高さ 18 行未満ならタブ、それ以外は 1 列
//
// 出どころ（Source）が無いときは区画がキューだけなので、1 列にはせず、auto と同じ大きさの基準でダッシュボードかタブにする
func (m Model) layoutKind() layoutKind {
	pref := m.layout
	if m.src == nil && pref != LayoutWide {
		pref = ""
	}
	switch pref {
	case LayoutWide:
		if m.height < dashMinHeight {
			return layoutTabs
		}
		return layoutWide
	case LayoutColumn:
		if m.height < columnMinHeight {
			return layoutTabs
		}
		return layoutColumn
	case LayoutAuto:
		switch {
		case m.height < dashMinHeight:
			return layoutTabs
		case m.width >= dashMinWidth:
			return layoutWide
		}
		return layoutColumn
	}
	if m.width >= dashMinWidth && m.height >= dashMinHeight {
		return layoutWide
	}
	return layoutTabs
}

// columnList は 1 列で、詳細を列いっぱいに開く前（ふだんの画面）かを返す。Enter で開ける
func (m Model) columnList() bool {
	return m.layoutKind() == layoutColumn && !m.open
}

// columnBodyHeight は 1 列の本体（ヘッダーと最下行を除く）の高さ
func (m Model) columnBodyHeight() int {
	return max(3, m.height-lipgloss.Height(m.header())-lipgloss.Height(m.footer()))
}

// columnDetailShown は 1 列のふだんの画面で、一番下に詳細の区画を出すかを返す
func (m Model) columnDetailShown() bool {
	return m.columnList() && m.columnBodyHeight() >= columnDetailMinBody
}

// columnBlind は 1 列で詳細がどこにも見えていないか（高さが足りず詳細の区画を出せない、ふだんの画面）を返す。
// このときだけ、中身を見ずに回答しないよう、回答と入力のキーと x を効かせない
func (m Model) columnBlind() bool {
	return m.columnList() && !m.columnDetailShown()
}

// toggleLayout は L で、ダッシュボードと 1 列を切り替える
func (m Model) toggleLayout() Model {
	if m.layoutKind() == layoutColumn {
		m.layout = LayoutWide
		m.status = "ダッシュボード（一覧と詳細の 2 列）にした。" + keyName(actToggleLayout) + " で 1 列に戻す"
	} else {
		m.layout = LayoutColumn
		m.status = "1 列にした。一番下に詳細、" + keyName(actOpen) + " で広げ、" + keyName(actClose) + " で戻る。" + keyName(actToggleLayout) + " でダッシュボードに戻す"
	}
	m.open, m.scroll = false, 0
	if k := m.layoutKind(); k == layoutTabs {
		m.status = "端末の高さが足りないので、タブの並びのまま"
	}
	return m
}

// stackFloor は、区画を縦に並べるときに、中身があれば最初に配る行数の上限。
// エージェントは 1 行に 1 terminal で、数が多くなりやすいので多めに配る
var stackFloor = map[pane]int{paneAgents: 6, paneQueue: 4, paneRequests: 4, panePlans: 2}

// agentsShare は、最低限を配った後、選んでいる区画より先にエージェントへ中身の分を回す上限（並べる高さの何分の 1 か）。
// キューが長く、キューを選んでいても（起動したときの状態）、エージェントの区画がキューに押されて小さくなりすぎないようにする
const agentsShare = 3

// agentsRestShare は、余った行をキューに回すときに、エージェントへ先に回す割合（余りの何分の 1 か）。
// キューが短いときに、キューの区画だけが空白で大きくならないようにする
const agentsRestShare = 3

// stackOrder は、最低限を配った後に中身の分を回す順
var stackOrder = []pane{paneAgents, paneQueue, paneRequests, panePlans}

// stackPart は縦に並べる区画 1 つ
type stackPart struct {
	entries [][]string
	sel     int
	empty   string
	need    int
	rows    int // 枠の中の行数。-1 は見出しだけに畳む
}

// stackParts は区画を合わせて h 行に縦に並べるときの、区画ごとの行数を決める。
//
//   - fold なら、選んでいない区画で中身が無いものは、見出しだけの 1 行に畳む（1 列だけ。ダッシュボードは高さに余裕がある）
//   - 区画ごとに、まず枠と最初の 1 項目（中身が無ければ空の案内の 1 行）を取る
//   - 残りは、区画ごとに stackFloor まで（エージェント・キュー・進行中・プランの順）、次にエージェントに h の agentsShare 分の 1 まで、
//     次に選んでいる区画に中身の分、次にほかの区画に中身の分（同じ順）を回し、それでも余れば rest に回す。
//     rest がキューのときは、余りの agentsRestShare 分の 1 を先にエージェントに回す
func (m Model) stackParts(w, h int, rest pane, fold bool) map[pane]*stackPart {
	inner := w - 2
	parts := map[pane]*stackPart{}
	used := 0
	for _, p := range m.panes() {
		entries, sel, empty := m.paneEntries(p, inner, true)
		need := 0
		for _, e := range entries {
			need += len(e)
		}
		// 最初は 1 項目ぶん（進行中とプランは 1 項目 2 行）。1 行だけだと 2 行の項目が 1 つも出ない
		first := 1
		if len(entries) > 0 {
			first = max(1, len(entries[0]))
		}
		pt := &stackPart{entries: entries, sel: sel, empty: empty, need: need, rows: first}
		if fold && need == 0 && p != m.focus {
			pt.rows = -1
			used++
		} else {
			used += 2 + first
		}
		parts[p] = pt
	}
	left := h - used
	give := func(p pane, upTo int) {
		pt := parts[p]
		if pt == nil || pt.rows < 0 || left <= 0 {
			return
		}
		add := min(left, max(0, upTo-pt.rows))
		pt.rows += add
		left -= add
	}
	// 最低限を先に配る。選んでいる区画（起動時はキュー）が長くても、エージェントに数行を残す
	for _, p := range stackOrder {
		if pt := parts[p]; pt != nil {
			give(p, min(pt.need, stackFloor[p]))
		}
	}
	if pt := parts[paneAgents]; pt != nil {
		give(paneAgents, min(pt.need, h/agentsShare))
	}
	give(m.focus, parts[m.focus].need)
	for _, p := range stackOrder {
		if pt := parts[p]; pt != nil {
			give(p, pt.need)
		}
	}
	if parts[rest] == nil || parts[rest].rows < 0 {
		rest = m.focus
	}
	if pt := parts[paneAgents]; rest == paneQueue && pt != nil {
		give(paneAgents, pt.rows+left/agentsRestShare)
	}
	give(rest, parts[rest].rows+left)
	return parts
}

// renderStack は stackParts で決めた行数で、区画を上から描く。note は選んでいる区画の見出しに足す
func (m Model) renderStack(parts map[pane]*stackPart, w int, note string) []string {
	var out []string
	for _, p := range m.panes() {
		pt := parts[p]
		if pt.rows < 0 {
			out = append(out, foldedBox(m.paneTitle(p), w))
			continue
		}
		lines, rnote := m.paneWindow(p, w-2, pt.entries, pt.sel, pt.rows)
		if len(pt.entries) == 0 {
			lines = []string{stMuted.Render(" " + pt.empty)}
		}
		title := m.paneTitle(p) + rnote
		if p == m.focus {
			title += note
		}
		out = append(out, box(title, lines, w, pt.rows+2, p == m.focus)...)
	}
	return out
}

// paneStack はダッシュボードの左の列。余った行はキューに回し、その一部をエージェントに回す
// （どちらも選んでいる区画に依らないので、v で区画を移っても、区画の高さが変わりにくい）
func (m Model) paneStack(w, h int) []string {
	return m.renderStack(m.stackParts(w, h, paneQueue, false), w, "")
}

// columnStack は 1 列の一覧の区画を、合わせて h 行に縦に並べる。余った行は選んでいる区画に回す
func (m Model) columnStack(w, h int) []string {
	note := ""
	if !m.columnDetailShown() {
		note = "  " + keyName(actOpen) + " で開く"
	}
	return m.renderStack(m.stackParts(w, h, m.focus, true), w, note)
}

// foldedBox は中身の無い区画を、見出しだけの 1 行に畳む
func foldedBox(title string, w int) string {
	t := truncate(title, max(1, w-4))
	return stBoxDim.Render("─ " + t + " " + strings.Repeat("─", max(0, w-3-lipgloss.Width(t))))
}

// columnView は 1 列の画面。ふだんは区画と一番下の詳細、Enter で開いたら詳細だけを列いっぱいに出す。
// 高さが足りないときは、ふだんの画面に詳細の区画を出さない
func (m Model) columnView(h int) string {
	if !m.open {
		if !m.columnDetailShown() {
			return strings.Join(padRows(m.columnStack(m.width, h), m.width, h), "\n")
		}
		dh := columnDetailHeight(h)
		lines := padRows(m.columnStack(m.width, h-dh), m.width, h-dh)
		// 続きがあるときは、位置と動かすキーを「Enter で広げる」より前に置く（狭い幅で切れるのは後ろから）
		title := "詳細 · " + paneName(m.focus)
		if note := m.detailNote(); note != "" {
			title += "（" + note + " · " + scrollHint() + "）"
		}
		title += "  " + keyName(actOpen) + " で広げる"
		lines = append(lines, box(title, m.detailRows(), m.width, dh, false)...)
		return strings.Join(lines, "\n")
	}
	title := "詳細 · " + paneName(m.focus)
	if note := m.detailNote(); note != "" {
		title += "（" + note + "）"
	}
	title += "  " + keyName(actClose) + " で一覧 · " + keyBoth(actLineDown, actLineUp) + " で上下 · " +
		keyBoth(actNextItem, actPrevItem) + " で前後"
	return strings.Join(box(title, m.detailRows(), m.width, h, true), "\n")
}

// detailRows は枠の中に出す詳細の行。detailSize の大きさで描き、左に 1 桁空ける
func (m Model) detailRows() []string {
	w, h, _ := m.detailSize()
	detail := strings.Split(m.paneDetail(m.focus, w, h), "\n")
	for i := range detail {
		detail[i] = " " + detail[i]
	}
	return detail
}

// padRows は行を h 行にそろえる
func padRows(lines []string, w, h int) []string {
	for len(lines) < h {
		lines = append(lines, strings.Repeat(" ", w))
	}
	return lines[:h]
}
