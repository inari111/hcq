package tui

import (
	"fmt"
	"image/color"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// 色は端末の 16 色だけを使い、端末のテーマに任せる。
// 記号は東アジアの幅が「あいまい」なもの（● ✓ ■ など）を避け、色と短い語で示す
var (
	stSel      = lipgloss.NewStyle().Reverse(true)
	stMuted    = lipgloss.NewStyle().Faint(true)
	stBold     = lipgloss.NewStyle().Bold(true)
	stWarn     = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	stOK       = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	stRec      = lipgloss.NewStyle().Foreground(lipgloss.Color("5")).Bold(true)
	stBorder   = lipgloss.NewStyle().BorderStyle(lipgloss.NormalBorder()).BorderRight(true)
	stBoxFocus = lipgloss.NewStyle().Foreground(lipgloss.Color("6"))
	stBoxTitle = lipgloss.NewStyle().Foreground(lipgloss.Color("6")).Bold(true)
	stBoxDim   = lipgloss.NewStyle().Faint(true)
	priColors  = map[string]color.Color{"P0": lipgloss.Color("1"), "P1": lipgloss.Color("3"), "P2": lipgloss.Color("4"), "P3": lipgloss.Color("8")}
	typeColors = map[string]color.Color{
		"decision": lipgloss.Color("5"), "review": lipgloss.Color("4"), "commit": lipgloss.Color("4"), "user-action": lipgloss.Color("3"),
		"blocked": lipgloss.Color("1"), "idea": lipgloss.Color("6"), "fyi": lipgloss.Color("8"),
	}
)

func typeStyle(t string) lipgloss.Style {
	if c, ok := typeColors[t]; ok {
		return lipgloss.NewStyle().Foreground(c)
	}
	return lipgloss.NewStyle()
}

// ダッシュボードにする端末の大きさ。これより小さいときは、区画をタブにして 1 つずつ出す
const (
	dashMinWidth  = 100
	dashMinHeight = 30
)

func (m Model) dashboard() bool {
	return m.layoutKind() == layoutWide
}

// View は画面を返す。中身は render が作る。alt screen で開く。
// 入力欄を開いているときだけ、端末の本物のカーソルを入力の位置に出す（IME の変換中の文字がそこに出る）。
// それ以外のときは隠す
func (m Model) View() tea.View {
	content := m.render()
	v := tea.NewView(content)
	v.AltScreen = true
	v.Cursor = m.cursor(content)
	return v
}

// cursor は入力欄のカーソルの位置。入力欄は画面の一番下（footer）にあり、1 行目は見出し、2 行目から入力の行
func (m Model) cursor(content string) *tea.Cursor {
	if m.mode == modeNormal || m.help || m.width == 0 {
		return nil
	}
	row, col := m.input.cursorCell(m.inputWidth(), m.inputRows())
	top := lipgloss.Height(content) - lipgloss.Height(m.footer()) // 入力欄の見出しの行
	y := min(top+1+row, max(0, m.height-1))
	x := min(lipgloss.Width(inputPrefix)+col, max(0, m.width-1))
	return tea.NewCursor(x, y)
}

// render は画面の文字列（色の付いた行を改行でつないだもの）。テストはこれを見る
func (m Model) render() string {
	if m.width == 0 {
		return "読み込み中…"
	}
	if m.help {
		return helpText
	}
	header := m.header()
	footer := m.footer()
	bodyH := max(3, m.height-lipgloss.Height(header)-lipgloss.Height(footer))
	var body string
	switch m.layoutKind() {
	case layoutWide:
		body = m.dashboardView(bodyH)
	case layoutColumn:
		body = m.columnView(bodyH)
	default:
		body = m.tabsView(bodyH)
	}
	return lipgloss.JoinVertical(lipgloss.Left, header, body, footer)
}

func paneName(p pane) string {
	switch p {
	case paneAgents:
		return "エージェント"
	case paneRequests:
		return "進行中"
	case panePlans:
		return "プラン"
	}
	return "キュー"
}

// header は見出しの行。待ち受けが動いていない org があれば、その下に出す
func (m Model) header() string {
	h := m.headerLine()
	if len(m.waitStopped) == 0 {
		return h
	}
	return h + "\n" + stWarn.Width(m.width).Render(waitStoppedText(m.waitStopped, m.width))
}

// waitStoppedText は、待ち受け（hcq wait）が動いていない org を知らせる文。
// 待ち受けは、司令塔が知らせを受け取ってからそのターンを終えるまでのあいだも動いていないので、どちらの場合に届くかを添える。
// 幅に収まらなければ、org の名前のあとで行を分ける。端末を左右に分けた狭い画面でも、org の名前と文を途中で切らずに読めるようにする
func waitStoppedText(orgs []string, width int) string {
	head := "待ち受けが動いていない: " + strings.Join(orgs, ", ")
	const note = "回答は、司令塔の今のターンが終わると届く。司令塔が止まっているなら届かない"
	if one := head + "（" + note + "）"; lipgloss.Width(one) <= width {
		return one
	}
	return head + "\n" + note
}

// headerLine は 1 行目。org の切り替えと件数、キーの案内
func (m Model) headerLine() string {
	mine, theirs := m.queueCounts()
	counts := fmt.Sprintf("あなたの番 %d · AI 対応中 %d", mine, theirs)
	if m.src != nil {
		counts += fmt.Sprintf(" · 進行中 %d", m.activeRequests())
		if m.showPlans {
			counts += fmt.Sprintf(" · プラン %d", len(m.plans))
		}
	}
	// 既定（未回答・終わっていないものだけ）のときは何も足さず、tab で全部を出したときだけ印を付ける
	if m.showAll {
		counts += " · " + stBold.Render("すべて表示")
	}
	s := stBold.Render("hcq") + "  "
	if m.layoutKind() == layoutTabs && len(m.panes()) > 1 {
		s += m.paneTabs() + "  "
	}
	keys := "  " + keyPair(actPrevOrg, actNextOrg) + " で org 切り替え · " + keyName(actHelp) + " でキー一覧"
	if len(m.panes()) > 1 {
		keys = "  " + keyPair(actNextPane, actPrevPane) + " 区画 · " + keyPair(actPrevOrg, actNextOrg) + " org · " +
			keyName(actToggleLayout) + " 列 · " + keyName(actHelp) + " キー"
	}
	one := s + m.orgTabs() + stMuted.Render("  "+counts+keys)
	cut := lipgloss.NewStyle().MaxWidth(m.width)
	// 1 列は高さに余裕があるので、1 行に収まらなければ行を分けて、件数とキーの案内を切らずに出す
	if m.layoutKind() == layoutColumn && lipgloss.Width(one) > m.width {
		lines := []string{s + m.orgTabs()}
		if rest := counts + keys; lipgloss.Width(rest) <= m.width {
			lines = append(lines, stMuted.Render(rest))
		} else {
			lines = append(lines, stMuted.Render(counts), stMuted.Render(strings.TrimLeft(keys, " ")))
		}
		for i, l := range lines {
			lines[i] = cut.Render(l)
		}
		return strings.Join(lines, "\n")
	}
	return cut.Render(one)
}

// activeRequests は終わっていない依頼の数
func (m Model) activeRequests() int {
	n := 0
	for _, r := range m.board.Requests {
		if r.Active() {
			n++
		}
	}
	return n
}

// orgTabs は all, org1, org2 ... を並べ、表示中のものを反転させる
func (m Model) orgTabs() string {
	var tabs []string
	for _, o := range append([]string{""}, m.orgs...) {
		label := o
		if o == "" {
			label = "all"
		}
		if o == m.org {
			tabs = append(tabs, stSel.Render(" "+label+" "))
		} else {
			tabs = append(tabs, stMuted.Render(" "+label+" "))
		}
	}
	return strings.Join(tabs, "")
}

// paneTabs は狭い画面で、区画をタブとして並べる
func (m Model) paneTabs() string {
	var tabs []string
	for _, p := range m.panes() {
		label := " " + paneName(p) + " "
		if p == m.focus {
			tabs = append(tabs, stBoxTitle.Reverse(true).Render(label))
		} else {
			tabs = append(tabs, stMuted.Render(label))
		}
	}
	return strings.Join(tabs, "")
}

// paneEntries は区画の一覧の行（項目ごとのまとまり）と、選んでいる項目の位置を返す
func (m Model) paneEntries(p pane, w int, compact bool) (entries [][]string, sel int, empty string) {
	switch p {
	case paneAgents:
		e, s := m.agentRows(w)
		return e, s, m.agentsEmpty()
	case paneRequests:
		e, s := m.requestRows(w)
		return e, s, m.requestsEmpty()
	case panePlans:
		e, s := m.planRows(w)
		return e, s, m.plansEmpty()
	}
	e, s := m.queueRows(w, compact)
	return e, s, m.queueEmpty()
}

// paneDetail は区画で選んでいるものの詳細
func (m Model) paneDetail(p pane, w, h int) string {
	switch p {
	case paneAgents:
		return m.agentDetail(w, h)
	case paneRequests:
		return m.requestDetail(w, h)
	case panePlans:
		return m.planDetail(w, h)
	}
	return m.detailView(w, h)
}

// windowEntries は、選んでいる項目が見えるように h 行を切り出す。
// first と last は出した項目の範囲（last は含まない）
func windowEntries(entries [][]string, sel, h int) (lines []string, first, last int) {
	if h <= 0 || len(entries) == 0 {
		return nil, 0, 0
	}
	start := 0
	if sel >= 0 {
		// sel が入るまで先頭を進める
		for {
			n := 0
			for _, e := range entries[start : sel+1] {
				n += len(e)
			}
			if n <= h || start >= sel {
				break
			}
			start++
		}
	}
	last = start
	for _, e := range entries[start:] {
		if len(lines)+len(e) > h {
			break
		}
		lines = append(lines, e...)
		last++
	}
	return lines, start, last
}

// paneWindow は区画の一覧を h 行に切り出し、見出しに添える知らせを返す。
// エージェントの区画は、収まらないときも根（司令塔）を残して子孫を畳む（agentWindow）。ほかの区画は選んでいる項目が見えるように切る
// w は entries を作ったときの幅
func (m Model) paneWindow(p pane, w int, entries [][]string, sel, h int) (lines []string, note string) {
	if p == paneAgents {
		return m.agentWindow(w, entries, sel, h)
	}
	lines, first, last := windowEntries(entries, sel, h)
	return lines, rangeNote(first, last, len(entries))
}

// rangeNote は一覧の一部だけを出しているときに、見出しに添える範囲
func rangeNote(first, last, total int) string {
	if first == 0 && last >= total {
		return ""
	}
	return fmt.Sprintf("（%d〜%d / %d）", first+1, last, total)
}

// paneTitle は区画の枠に出す見出し
func (m Model) paneTitle(p pane) string {
	switch p {
	case paneAgents:
		return m.agentsTitle()
	case paneRequests:
		return fmt.Sprintf("進行中 %d", m.activeRequests())
	case panePlans:
		return fmt.Sprintf("プラン %d", len(m.plans))
	}
	mine, theirs := m.queueCounts()
	return fmt.Sprintf("キュー  あなたの番 %d · AI 対応中 %d", mine, theirs)
}

// dashboardView は左に区画を縦に並べ、右に選んでいる区画の詳細を出す
func (m Model) dashboardView(h int) string {
	leftW := max(44, m.width*45/100)
	rightW := m.width - leftW

	left := m.paneStack(leftW, h)
	title := "詳細 · " + paneName(m.focus)
	if note := m.detailNote(); note != "" {
		title += "（" + note + " · " + scrollHint() + "）"
	}
	right := box(title, m.detailRows(), rightW, h, false)

	out := make([]string, 0, h)
	for i := 0; i < h; i++ {
		l, r := "", ""
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			r = right[i]
		}
		out = append(out, fit(l, leftW)+r)
	}
	return strings.Join(out, "\n")
}

// tabsView は狭い画面で、選んでいる区画だけを今までの 2 列（一覧と詳細）で出す
func (m Model) tabsView(h int) string {
	leftW := max(24, m.width*38/100)
	rightW := max(20, m.width-leftW-3)
	entries, sel, empty := m.paneEntries(m.focus, leftW, false)
	lines, note := m.paneWindow(m.focus, leftW, entries, sel, h)
	if m.focus == paneAgents && note != "" && h > 1 {
		// タブには区画の見出しが無いので、畳んだ・隠したことは一覧の最後の行で知らせる
		lines, note = m.paneWindow(m.focus, leftW, entries, sel, h-1)
		lines = append(lines, stMuted.Render(" "+strings.Trim(note, "（）")))
	}
	if len(entries) == 0 {
		lines = []string{stMuted.Render(empty)}
	}
	// 折り返すと行数が変わり、選んでいる項目が画面から外れるので、行ごとに幅で切る
	for i, l := range lines {
		lines[i] = fit(l, leftW)
	}
	left := stBorder.Height(h).Render(strings.Join(lines, "\n"))
	// タブには枠が無いので、詳細が収まらないときは、詳細の下の 1 行に位置を出す（detailSize で 1 行空けてある）
	dw, dh, _ := m.detailSize()
	detail := m.paneDetail(m.focus, dw, dh)
	if note := m.detailNote(); note != "" {
		detail = strings.Join(padRows(strings.Split(detail, "\n"), 0, dh), "\n") + "\n" + stMuted.Render(truncate(note+"（"+scrollHint()+"）", dw))
	}
	right := lipgloss.NewStyle().Width(rightW).PaddingLeft(1).Render(detail)
	return lipgloss.JoinHorizontal(lipgloss.Top, left, right)
}

// box は見出し付きの枠を描く。中身の各行は幅に合わせて切るか空白で埋める
func box(title string, body []string, w, h int, focused bool) []string {
	bs, ts := stBoxDim, stBoxDim
	if focused {
		bs, ts = stBoxFocus, stBoxTitle
	}
	inner := max(1, w-2)
	t := truncate(title, max(1, inner-3))
	dashes := max(0, w-4-lipgloss.Width(t))
	out := []string{bs.Render("┌ ") + ts.Render(t) + bs.Render(" "+strings.Repeat("─", dashes)+"┐")}
	for i := 0; i < h-2; i++ {
		l := ""
		if i < len(body) {
			l = body[i]
		}
		out = append(out, bs.Render("│")+fit(l, inner)+bs.Render("│"))
	}
	out = append(out, bs.Render("└"+strings.Repeat("─", inner)+"┘"))
	return out
}

// fit は色の付いた 1 行を w 桁に切るか、空白で埋める
func fit(s string, w int) string {
	if lipgloss.Width(s) > w {
		s = lipgloss.NewStyle().MaxWidth(w).Render(s)
	}
	return s + strings.Repeat(" ", max(0, w-lipgloss.Width(s)))
}

// pad は色の無い文字を w 桁まで空白で埋める
func pad(s string, w int) string {
	return s + strings.Repeat(" ", max(0, w-lipgloss.Width(s)))
}

func truncate(s string, w int) string {
	if lipgloss.Width(s) <= w {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if lipgloss.Width(b.String()+string(r)) > w-1 {
			break
		}
		b.WriteRune(r)
	}
	return b.String() + "…"
}

// inputPrefix は入力欄の各行の頭に付ける印
const inputPrefix = "│ "

// inputWidth は入力欄で文字を折り返す幅
func (m Model) inputWidth() int {
	return max(4, m.width-lipgloss.Width(inputPrefix))
}

// inputRows は入力欄に出す行数の上限。超えた分はカーソルのある行を含むように窓をずらす
func (m Model) inputRows() int {
	return max(1, min(10, m.height/3))
}

func (m Model) footer() string {
	var label, keys string
	switch m.mode {
	case modeDraft:
		label, keys = "コメント", "Enter 下書き · ctrl+j 改行 · Esc 閉じる · ctrl+u 消す"
	case modeReject:
		label, keys = "差し戻す理由", "Enter 送る · ctrl+j 改行 · Esc やめる · ctrl+u 消す"
	case modeReply:
		label, keys = "AI に返すコメント（項目は開いたまま）", "Enter 送る · ctrl+j 改行 · Esc 閉じる · ctrl+u 消す"
	default:
		return stMuted.Render(truncate(m.status, max(2, m.width)))
	}
	lines, from, total := m.input.view(m.inputWidth(), m.inputRows())
	// 狭い画面ではキーの案内から切れるよう、出している範囲を先に置く
	head := label
	if total > len(lines) {
		head += fmt.Sprintf("（%d〜%d / %d 行）", from+1, from+len(lines), total)
	}
	head += "  " + keys
	// truncate は ANSI 入りの文字列を数えられないので、切ってから色を付ける
	out := []string{stMuted.Render(truncate(head, max(2, m.width)))}
	for _, l := range lines {
		out = append(out, stMuted.Render(inputPrefix)+l)
	}
	return strings.Join(out, "\n")
}
