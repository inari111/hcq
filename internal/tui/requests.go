package tui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/inari111/hcq/internal/hc"
	"github.com/inari111/hcq/internal/overview"
	"github.com/inari111/hcq/internal/plain"
	"github.com/inari111/hcq/internal/queue"
	"github.com/inari111/hcq/internal/request"
)

func (m *Model) gotBoard(msg boardMsg) {
	m.boardOK = true
	switch {
	case errors.Is(msg.err, queue.ErrNoRequests):
		m.board, m.boardErr = overview.Board{}, "この org は進行中を記録していない（requests/ が無い）"
	case msg.err != nil:
		m.board, m.boardErr = overview.Board{}, "読み込めない: "+msg.err.Error()
	default:
		m.board, m.boardErr = printableBoard(msg.board), ""
	}
	if m.selReqIndex() < 0 {
		m.selReq = ""
		if len(m.board.Requests) > 0 {
			r := m.board.Requests[0]
			m.selReq = itemKey(r.Org, r.ID)
		}
	}
}

// printableBoard は、依頼と紐づいた項目の文から制御文字を落とす（queue.Item.Printable と同じ理由）
func printableBoard(b overview.Board) overview.Board {
	b.Requests = slices.Clone(b.Requests)
	for i := range b.Requests {
		r := &b.Requests[i]
		r.Title, r.Summary = plain.Line(r.Title), plain.Block(r.Summary)
		r.Notes, r.Items, r.Timeline = slices.Clone(r.Notes), slices.Clone(r.Items), slices.Clone(r.Timeline)
		for j := range r.Notes {
			r.Notes[j].Text = plain.Block(r.Notes[j].Text)
		}
		for j := range r.Items {
			r.Items[j] = r.Items[j].Printable()
		}
		for j := range r.Timeline {
			e := &r.Timeline[j]
			e.Who, e.Text, e.Ref = plain.Line(e.Who), plain.Line(e.Text), plain.Line(e.Ref)
		}
	}
	return b
}

func (m Model) selReqIndex() int {
	for i, r := range m.board.Requests {
		if itemKey(r.Org, r.ID) == m.selReq {
			return i
		}
	}
	return -1
}

func (m Model) selRequest() *overview.RequestView {
	if i := m.selReqIndex(); i >= 0 {
		return &m.board.Requests[i]
	}
	return nil
}

func (m Model) moveRequest(delta int) Model {
	rs := m.board.Requests
	if len(rs) == 0 {
		return m
	}
	i := max(0, min(len(rs)-1, m.selReqIndex()+delta))
	if k := itemKey(rs[i].Org, rs[i].ID); k != m.selReq {
		m.selReq, m.scroll = k, 0
	}
	return m
}

// updateRequests は進行中の区画を選んでいるときのキー
func (m Model) updateRequests(key string) (tea.Model, tea.Cmd) {
	r := m.selRequest()
	if r == nil || m.busy {
		return m, nil
	}
	org, id, title := r.Org, r.ID, r.Title
	if m.columnBlind() && key == "x" {
		m.status = keyName(actOpen) + " で詳細を開いてから閉じる"
		return m, nil
	}
	switch {
	case key == "x" && r.Active():
		// 司令塔に知らせるので、押し間違えで閉じないよう 2 回押させる
		if m.closeArm != m.selReq {
			m.closeArm = m.selReq
			m.status = "もう一度 x を押すと「" + title + "」を閉じて、司令塔（" + org + "）に知らせる"
			return m, nil
		}
		m.closeArm = ""
		m.busy = true
		m.status = "閉じている…"
		src := m.src
		return m, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), hcTimeout)
			defer cancel()
			got, err := src.CloseRequest(ctx, org, id, "tui")
			switch {
			case err != nil:
				return doneMsg{text: err.Error(), reloadBoard: true}
			case got.Undelivered():
				return doneMsg{text: "依頼を閉じた（司令塔に知らせられなかった: " + deliveryError(got) + "。d で送り直す）", reloadBoard: true}
			// 閉じたあとに pending のまま戻るのは、Rex で動く org だけ（hc で動く org は、送った結果を書いてから戻る）
			case got.Delivery != nil && got.Delivery.State == request.DeliveryPending:
				return doneMsg{text: "依頼を閉じた（司令塔（" + org + "）には、待ち受けが知らせる）", reloadBoard: true}
			}
			return doneMsg{text: "依頼を閉じて、司令塔（" + org + "）に知らせた", reloadBoard: true}
		}
	case key == "d" && r.Undelivered():
		m.busy = true
		src := m.src
		return m, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), hcTimeout)
			defer cancel()
			got, err := src.RedeliverRequest(ctx, org, id)
			switch {
			case err != nil:
				return doneMsg{text: err.Error(), reloadBoard: true}
			case got.Undelivered():
				return doneMsg{text: "まだ届かない: " + deliveryError(got), reloadBoard: true}
			case got.Delivery != nil && got.Delivery.State == request.DeliveryPending:
				return doneMsg{text: requeuedText, reloadBoard: true}
			}
			return doneMsg{text: "閉じたことを司令塔に送り直した", reloadBoard: true}
		}
	case key == "y":
		c, ok := attachTarget(r.Children)
		if !ok {
			m.status = "この依頼には子がいない"
			return m, nil
		}
		if p := c.Rex; p != nil {
			// Rex で動く org の子は、hcq から開かない。画面を読むコマンドを写し、開く場所を出す
			text, where := p.Capture, p.Where()
			return m, m.run(func() (string, error) {
				return "「" + text + "」をコピーした（Rex のペインに貼ると、子の画面を読める。開くのは Rex.app で、" + where + "）", clipboard(text)
			})
		}
		text := "hc attach " + c.Label()
		return m, m.run(func() (string, error) {
			return "「" + text + "」をコピーした（ターミナルのタブか分割に貼って開く。ctrl+\\ で戻れる）", clipboard(text)
		})
	}
	return m, nil
}

func deliveryError(r request.Request) string {
	if r.Delivery == nil || r.Delivery.Error == "" {
		return "理由は不明"
	}
	return r.Delivery.Error
}

// attachTarget は y で写す子を選ぶ。生きている子の最初、いなければ最初の子
func attachTarget(cs []hc.Terminal) (hc.Terminal, bool) {
	for _, c := range cs {
		if c.Live() {
			return c, true
		}
	}
	if len(cs) > 0 {
		return cs[0], true
	}
	return hc.Terminal{}, false
}

// viewStyle は依頼の表示上の状態の色
func viewStyle(v string) lipgloss.Style {
	switch v {
	case request.ViewYourTurn:
		return lipgloss.NewStyle().Foreground(lipgloss.Color("3")).Bold(true)
	case request.ViewStale, request.ViewNoUnanswered:
		return lipgloss.NewStyle().Foreground(lipgloss.Color("1")).Bold(true)
	case request.StateWorking:
		return lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	case request.StateWaiting:
		return lipgloss.NewStyle().Foreground(lipgloss.Color("4"))
	}
	return stMuted
}

// childState は子の状態を短い語にする
func childState(c hc.Terminal) string {
	if !c.Live() {
		return "終了"
	}
	if c.Status == "" {
		return "動作中"
	}
	return c.Status
}

// ago は経過時間を短く出す
func ago(t, now time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "たった今"
	case d < time.Hour:
		return fmt.Sprintf("%d 分前", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d 時間前", int(d.Hours()))
	}
	return fmt.Sprintf("%d 日前", int(d.Hours()/24))
}

// childSummary は依頼の子を 1 行にまとめる
func (m Model) childSummary(r overview.RequestView) string {
	switch {
	case len(r.Children) == 0 && r.ChildrenError != "":
		return "子 （" + r.ChildrenSource() + " から読めない）"
	case len(r.Children) == 0:
		return "子なし"
	}
	// 生きている子を先に出す（y で写す子と同じ）。終わった worker のあとに次の worker を紐づけたとき、終わった子で隠れないように
	c, _ := attachTarget(r.Children)
	s := "子 " + c.Label() + "  " + childState(c)
	if n := len(r.Children) - 1; n > 0 {
		s += fmt.Sprintf(" ほか %d", n)
	}
	return s
}

// requestRows は進行中の一覧。1 依頼 2 行。最後に、どの依頼にも紐づかない子を 1 行で出す
func (m Model) requestRows(w int) (entries [][]string, sel int) {
	sel = -1
	focused := m.focus == paneRequests
	now := m.now()
	for i, r := range m.board.Requests {
		isSel := itemKey(r.Org, r.ID) == m.selReq
		if isSel {
			sel = i
		}
		label := viewStyle(r.View).Render(r.ViewLabel)
		labelW := lipgloss.Width(r.ViewLabel)
		if r.Undelivered() {
			// 閉じたが司令塔に知らせられていない依頼は、完了でも既定の一覧に残る（d で送り直す）
			label += stWarn.Render(" · 未配達")
			labelW += lipgloss.Width(" · 未配達")
		}
		if tag := noticeTag(r.Notice, " · "); tag != "" {
			label += tag
			labelW += lipgloss.Width(tag)
		}
		head := " "
		if m.org == "" {
			head += r.Org + "  "
		}
		room := max(4, w-lipgloss.Width(head)-labelW-3)
		title := truncate(strings.Join(strings.Fields(r.Title), " "), room)
		switch {
		case isSel && focused:
			title = stSel.Render(title)
		case isSel:
			title = stBold.Render(title)
		case !r.Active():
			title = stMuted.Render(title)
		}
		line2 := "   " + m.childSummary(r)
		if r.UserTurn > 0 {
			line2 += fmt.Sprintf(" · 判断待ち %d", r.UserTurn)
		}
		if r.View == request.ViewStale {
			line2 += " · " + strings.TrimSuffix(ago(r.UpdatedAt, now), "前") + "更新なし"
		} else {
			line2 += " · " + ago(r.UpdatedAt, now)
		}
		if r.Undelivered() {
			line2 += " · d で送り直す"
		}
		line2 = stMuted.Render(truncate(line2, w))
		entries = append(entries, []string{head + title + "  " + label, line2})
	}
	if n := len(m.board.Unlinked); n > 0 {
		var names []string
		onRex := false
		for _, c := range m.board.Unlinked {
			name := c.Label()
			if v := c.Labels[request.LabelKey]; v != "" {
				name += "（hcq.req=" + v + " の依頼が無い）"
			}
			onRex = onRex || c.Rex != nil
			names = append(names, name)
		}
		line := fmt.Sprintf(" 依頼に紐づかない子 %d: %s", n, strings.Join(names, ", "))
		if onRex {
			line += "（Rex の子は hcq req child で紐づける）"
		}
		entries = append(entries, []string{stWarn.Render(truncate(line, w))})
	}
	return entries, sel
}

func (m Model) requestsEmpty() string {
	if !m.boardOK {
		switch fromHC, fromRex := m.scopeSources(); {
		case fromHC && fromRex:
			return "読み込み中…（hc と Rex に子の状態を聞いている）"
		case fromRex:
			return "読み込み中…（Rex に子の状態を聞いている）"
		}
		return "読み込み中…（hc に子の状態を聞いている）"
	}
	if m.boardErr != "" {
		return m.boardErr
	}
	var from []string
	if m.board.HCError != "" {
		from = append(from, "hc")
	}
	if m.board.RexError != "" {
		from = append(from, "Rex")
	}
	if len(from) > 0 && len(m.board.Unlinked) == 0 {
		return "進行中の依頼は無い（" + strings.Join(from, "・") + " から読めない）"
	}
	return "進行中の依頼は無い"
}

// requestDetail は依頼の詳細
func (m Model) requestDetail(w, h int) string {
	r := m.selRequest()
	if r == nil {
		return stMuted.Render(m.requestsEmpty())
	}
	wrap := lipgloss.NewStyle().Width(w)
	var b []string
	add := func(s string) { b = append(b, wrap.Render(s)) }
	now := m.now()
	add(stMuted.Render(fmt.Sprintf("%s · 依頼 %s · %s から", r.Org, r.ID, r.CreatedAt.Local().Format("01/02 15:04"))))
	add(stBold.Render(r.Title))
	if r.Summary != "" {
		add(r.Summary)
	}
	add("")
	add(viewStyle(r.View).Render("状態: "+r.ViewLabel) + stMuted.Render(fmt.Sprintf("（記録: %s · %s に更新、%s）", r.State, r.UpdatedAt.Local().Format("01/02 15:04"), ago(r.UpdatedAt, now))))
	switch {
	case r.Undelivered():
		add(stWarn.Render("閉じたことを司令塔に知らせられていない: " + deliveryError(r.Request) + "（d で送り直す）"))
	case r.Notice == queue.NoticeUnread:
		add(stWarn.Render(fmt.Sprintf("閉じたことを司令塔に知らせたが、司令塔がまだ片付けていない（知らせ %d 回 · 最後は %s）", r.Delivery.Attempts, r.Delivery.At.Local().Format("15:04"))))
	case r.Notice == queue.NoticeQueued:
		add(stMuted.Render("閉じたことは、待ち受け（hcq wait）がこれから司令塔に知らせる"))
	}
	if r.View == request.ViewNoUnanswered {
		add(stWarn.Render("ユーザー待ち（waiting）だが、判断を送れる未回答の項目がキューに無い。回答した直後なら、司令塔が作業中に戻すのを待つ。" +
			"それ以外なら、司令塔に、hcq add で項目を出して hcq req link でこの依頼に紐づけるよう頼む"))
	}
	add("")
	add(stBold.Render("子"))
	switch {
	case len(r.Children) == 0 && r.ChildrenError != "":
		add("  " + stMuted.Render("（"+r.ChildrenError+"）"))
	case len(r.Children) == 0:
		add("  " + stMuted.Render("なし"))
	case r.ChildrenFrom == overview.ChildrenFromRex:
		// hcq から開かないので、開く場所をいつも出す（子の名前がタブの名前）
		add("  " + stMuted.Render("（Rex のセッション "+r.Org+" のタブ。開くのは Rex.app で）"))
	}
	for _, c := range r.Children {
		s := "  " + c.Label() + "  " + childState(c)
		if c.Title != "" {
			s += "  " + stMuted.Render(c.Title)
		}
		add(s)
	}
	if len(r.Items) > 0 {
		add("")
		add(stBold.Render(fmt.Sprintf("キュー（判断待ち %d）", r.UserTurn)))
		for _, it := range r.Items {
			add("  " + priLabel(it.Priority) + " " + it.Type + "  " + strings.Join(strings.Fields(it.Title), " ") + queueTags(it))
		}
	}
	if r.Plan != "" {
		add("")
		add(stBold.Render("プラン"))
		add("  " + m.planLine(r.Plan))
	}
	if len(r.Notes) > 0 {
		add("")
		add(stBold.Render("メモ"))
		for _, n := range r.Notes {
			add("  " + stMuted.Render(n.At.Local().Format("01/02 15:04")) + "  " + n.Text)
		}
	}
	var keys []string
	if r.Active() {
		keys = append(keys, "x 閉じる（司令塔に知らせる）")
	}
	if r.Undelivered() {
		keys = append(keys, "d 送り直す")
	}
	switch {
	case len(r.Children) > 0 && r.ChildrenFrom == overview.ChildrenFromRex:
		keys = append(keys, "y 子の画面を読む rex capture をコピー")
	case len(r.Children) > 0:
		keys = append(keys, "y 子への hc attach をコピー")
	}
	if len(keys) > 0 {
		add("")
		add(stMuted.Render(strings.Join(keys, " · ")))
	}
	// タイムラインは長くなるので最後に置く（キーの案内が下に押し出されないように）
	if len(r.Timeline) > 0 {
		add("")
		add(stBold.Render("タイムライン") + stMuted.Render("（新しい順）"))
		shown := r.Timeline[:min(len(r.Timeline), timelineLimit)]
		for _, e := range shown {
			b = append(b, timelineLine(e, w))
		}
		if n := len(r.Timeline) - len(shown); n > 0 {
			add(stMuted.Render(fmt.Sprintf("  ほか %d 件（古いもの。ブラウザの進行中ですべて見られる）", n)))
		}
	}
	return m.window(b, h)
}

// planLine は依頼に付いたプランを、読んだプランの中から探して 1 行にする。見つからなければパスだけ
func (m Model) planLine(path string) string {
	for _, p := range m.plans {
		if p.Path == path {
			done, total := p.Progress()
			return p.Name() + "  " + bar(done, total) + fmt.Sprintf(" %d/%d", done, total)
		}
	}
	name := filepath.Base(filepath.Dir(path)) + "/" + filepath.Base(path)
	if !m.showPlans {
		// プランの区画を出さないときは走査しないので、進み具合は分からない
		return name
	}
	return name + stMuted.Render("（プランの区画に無い）")
}

// timelineLimit は依頼の詳細に出すタイムラインの行数。古いものは「ほか N 件」にまとめる
const timelineLimit = 10

// timelineKinds はタイムラインの種類ごとの語
var timelineKinds = map[string]string{
	overview.EventCreated:  "作成",
	overview.EventNote:     "メモ",
	overview.EventNotified: "知らせ",
	overview.EventItem:     "項目",
	overview.EventComment:  "打ち返し",
	overview.EventReply:    "返事",
	overview.EventAnswer:   "回答",
	overview.EventChild:    "子",
}

// timelineStyle はタイムラインの種類の色
func timelineStyle(e overview.Event) lipgloss.Style {
	switch {
	case e.Warn:
		return stWarn
	case e.Kind == overview.EventChild:
		return statusStyle(e.Text)
	case e.Kind == overview.EventItem:
		return lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	case e.Kind == overview.EventComment:
		return stRec
	case e.Kind == overview.EventReply:
		return lipgloss.NewStyle().Foreground(lipgloss.Color("6"))
	case e.Kind == overview.EventAnswer:
		return stOK
	}
	return stMuted
}

// timelineLine はタイムラインの 1 行。幅に収まらない分は切る（全文はメモの節・項目の詳細・ブラウザで読む）
//
//	11/17 12:41  回答    あなた  choose A（そのまま） · published_at を移すか
func timelineLine(e overview.Event, w int) string {
	kind := timelineKinds[e.Kind]
	if kind == "" {
		kind = e.Kind
	}
	head := "  " + e.At.Local().Format("01/02 15:04") + "  "
	kind += strings.Repeat(" ", max(2, 10-lipgloss.Width(kind)))
	body := e.Text
	if e.Who != "" {
		body = e.Who + "  " + body
	}
	ref := ""
	if e.Ref != "" {
		ref = " · " + e.Ref
	}
	room := max(4, w-lipgloss.Width(head)-lipgloss.Width(kind))
	text := truncate(body+ref, room)
	if len(text) > len(body) && strings.HasPrefix(text, body) {
		// 項目の題の部分だけ淡くする（切ったときは残っている分だけ）
		text = body + stMuted.Render(text[len(body):])
	}
	return stMuted.Render(head) + timelineStyle(e).Render(kind) + text
}
