package tui

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/inari111/hcq/internal/plain"
	"github.com/inari111/hcq/internal/queue"
)

func (m Model) selIndex() int {
	for i, it := range m.items {
		if it.Org == m.selOrg && it.ID == m.selID {
			return i
		}
	}
	return -1
}

func (m *Model) selectItem(it queue.Item) {
	m.selOrg, m.selID = it.Org, it.ID
}

func (m Model) moveItem(delta int) (tea.Model, tea.Cmd) {
	if len(m.items) == 0 {
		return m, nil
	}
	i := max(0, min(len(m.items)-1, m.selIndex()+delta))
	if i == m.selIndex() {
		return m, nil
	}
	m.selectItem(m.items[i])
	m.detail = nil
	m.scroll = 0
	return m, m.loadDetail()
}

// noQueue は、表示中の org がキューを使っていないかを返す（requests だけの org）
func (m Model) noQueue() bool {
	return m.org != "" && !m.svc.Queues.HasQueue(m.org)
}

// updateQueue はキューの区画を選んでいるときのキー。回答のキーはここでだけ効く
func (m Model) updateQueue(key string) (tea.Model, tea.Cmd) {
	it := m.detail
	if it == nil || m.busy {
		return m, nil
	}
	open := it.Status == queue.StatusOpen
	key2 := itemKey(it.Org, it.ID)
	// 1 列で詳細がどこにも見えていない（高さが足りない）ときは、中身を見ずに回答しないよう、回答と入力のキーを効かせない
	if m.columnBlind() && answerKey(key) {
		m.status = keyName(actOpen) + " で詳細を開いてから回答する"
		return m, nil
	}
	switch {
	case len(key) == 1 && key >= "1" && key <= "9" && it.Type == "decision" && open:
		n, _ := strconv.Atoi(key)
		if n <= len(it.Options) {
			return m.answer("choose", it.Options[n-1].Key)
		}
	case key == "a" && open && queue.PrimaryAction(it.Type) != "":
		return m.answer(queue.PrimaryAction(it.Type), "")
	case key == "r" && open && queue.NegativeAction(it.Type) != "":
		if m.drafts[key2] != "" {
			return m.answer(queue.NegativeAction(it.Type), "")
		}
		m.mode, m.input = modeReject, newEditor("")
	case key == "c" && open:
		m.mode, m.input = modeDraft, newEditor(m.drafts[key2])
	case key == "m" && open:
		// r と同じく、下書きがあればそれをすぐ返す。無ければ入力欄を開く
		if m.drafts[key2] != "" {
			return m.reply()
		}
		m.mode, m.input = modeReply, newEditor("")
	case key == "s" && open:
		org, id := it.Org, it.ID
		return m, m.run(func() (string, error) {
			st, err := m.svc.Queues.Store(org)
			if err != nil {
				return "", err
			}
			_, err = st.Snooze(id, time.Now().Add(time.Hour))
			return "1 時間後回しにした", err
		})
	case key == "b":
		org, id := it.Org, it.ID
		return m, m.run(func() (string, error) {
			st, err := m.svc.Queues.Store(org)
			if err != nil {
				return "", err
			}
			got, err := st.ToggleBrain(id)
			if got.Brain {
				return "brain の印を付けた", err
			}
			return "brain の印を外した", err
		})
	case key == "y" && it.Copy != "":
		// 画面に出している文と同じものをコピーする
		text := it.Printable().Copy
		return m, m.run(func() (string, error) {
			return "コピーした", clipboard(text)
		})
	case key == "o" && len(it.Evidence) > 0:
		item := *it
		return m, m.run(func() (string, error) {
			st, err := m.svc.Queues.Store(item.Org)
			if err != nil {
				return "", err
			}
			var paths []string
			for _, name := range item.Evidence {
				p, err := st.EvidencePath(item, name)
				if err != nil {
					return "", err
				}
				paths = append(paths, p)
			}
			return fmt.Sprintf("証跡を %d 件開いた", len(paths)), exec.Command("open", paths...).Run()
		})
	case key == "l" && len(it.Links) > 0:
		var urls []string
		for _, l := range it.Printable().Links {
			if strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "http://") {
				urls = append(urls, l)
			}
		}
		if len(urls) > 0 {
			return m, m.run(func() (string, error) {
				return fmt.Sprintf("リンクを %d 件開いた", len(urls)), exec.Command("open", urls...).Run()
			})
		}
	case key == "d" && it.Delivery != nil && it.Delivery.State == queue.DeliveryUndelivered:
		org, id := it.Org, it.ID
		m.busy = true
		return m, m.run(func() (string, error) {
			got, err := m.svc.Redeliver(context.Background(), org, id)
			// Delivery が nil なのは、送っている間に AI が返事をしたとき。返事が来たので届いている
			switch {
			case err == nil && got.Delivery != nil && got.Delivery.State == queue.DeliveryPending:
				return requeuedText, nil
			case err == nil && got.Delivery != nil && got.Delivery.State != queue.DeliveryDelivered:
				return "まだ届かない: " + got.Delivery.Error, nil
			}
			return "送り直した", err
		})
	}
	return m, nil
}

// answerKey は回答と入力のキー（1〜9 / a / r / m / c）かを返す
func answerKey(key string) bool {
	switch key {
	case "a", "r", "m", "c":
		return true
	}
	return len(key) == 1 && key >= "1" && key <= "9"
}

// clipboard は文字をクリップボードに入れる。テストでは差し替える
var clipboard = copyText

// copyText は文字をクリップボードに入れる（macOS の pbcopy）
func copyText(text string) error {
	cmd := exec.Command("pbcopy")
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
}

func (m Model) updateInput(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "esc":
		m.saveDraft()
		m.mode = modeNormal
		return m, nil
	case "alt+enter", "ctrl+j":
		// alt+Enter は端末で Option を Meta にしたときに届く
		m.input.insert([]rune{'\n'})
		return m, nil
	case "enter":
		m.saveDraft()
		if m.mode == modeReject && m.detail != nil {
			m.mode = modeNormal
			return m.answer(queue.NegativeAction(m.detail.Type), "")
		}
		if m.mode == modeReply && m.detail != nil {
			m.mode = modeNormal
			return m.reply()
		}
		m.mode = modeNormal
		m.status = "コメントを下書きにした。次の回答に付く"
		return m, nil
	case "backspace":
		m.input.backspace()
	case "ctrl+u":
		m.input.clear()
	case "left":
		m.input.left()
	case "right":
		m.input.right()
	case "up":
		m.input.vertical(m.inputWidth(), -1)
	case "down":
		m.input.vertical(m.inputWidth(), 1)
	default:
		// 文字（IME で確定した文字・空白も含む）は Text で届く。ctrl+d などの文字の無いキーは何もしない
		if k.Text != "" {
			m.input.insert([]rune(k.Text))
		}
	}
	return m, nil
}

func (m *Model) saveDraft() {
	if m.selID == "" {
		return
	}
	if s := strings.TrimSpace(m.input.String()); s != "" {
		m.drafts[m.selKey()] = s
	} else {
		delete(m.drafts, m.selKey())
	}
}

func (m Model) answer(action, choice string) (tea.Model, tea.Cmd) {
	it := m.detail
	comment := m.drafts[itemKey(it.Org, it.ID)]
	org, id := it.Org, it.ID
	// 画面に出していたやり取りの件数。その後に AI が項目を直していたら、見ていない中身への回答になるので断らせる
	seen := len(it.Thread)
	m.busy = true
	m.status = "送っている…"
	return m, func() tea.Msg {
		got, err := m.svc.Answer(context.Background(), org, id, queue.Answer{Action: action, Choice: choice, Comment: comment, Via: "tui", Seen: &seen})
		switch {
		case errors.Is(err, queue.ErrChanged):
			// 一覧を読み直すと、選んでいる項目の詳細も読み直す
			return doneMsg{text: err.Error(), reload: true}
		case errors.Is(err, queue.ErrAlreadyAnswered):
			return doneMsg{text: "ほかの画面で回答済み", reload: true}
		case err != nil:
			return doneMsg{text: err.Error()}
		case got.Delivery != nil && got.Delivery.State == queue.DeliveryUndelivered:
			return doneMsg{text: "回答した（未配達: " + got.Delivery.Error + "。d で送り直す）", reload: true}
		}
		return doneMsg{text: fmt.Sprintf("回答した: %s %s", action, plain.Line(choice)), reload: true}
	}
}

// reply は下書きのコメントを AI に返す。項目は開いたまま、ボールは AI に移る
func (m Model) reply() (tea.Model, tea.Cmd) {
	it := m.detail
	key := itemKey(it.Org, it.ID)
	comment := m.drafts[key]
	if strings.TrimSpace(comment) == "" {
		m.status = "AI に返すコメントが空"
		return m, nil
	}
	org, id := it.Org, it.ID
	m.busy = true
	m.status = "送っている…"
	return m, func() tea.Msg {
		got, err := m.svc.Reply(context.Background(), org, id, comment, "tui")
		switch {
		case errors.Is(err, queue.ErrAlreadyAnswered):
			return doneMsg{text: "ほかの画面で回答済み", reload: true}
		case err != nil:
			return doneMsg{text: err.Error()}
		case got.Delivery != nil && got.Delivery.State == queue.DeliveryUndelivered:
			return doneMsg{text: "AI に返した（未配達: " + got.Delivery.Error + "。d で送り直す）", reload: true, clearDraft: key}
		case got.Delivery != nil && got.Delivery.State == queue.DeliveryNoTarget:
			return doneMsg{text: "コメントを残した（from が空なので、どこにも送っていない）", reload: true, clearDraft: key}
		}
		return doneMsg{text: "AI に返した（項目は開いたまま）", reload: true, clearDraft: key}
	}
}

// queueCounts はユーザーの番と AI の番の項目を数える
func (m Model) queueCounts() (mine, theirs int) {
	for _, it := range m.items {
		switch it.Turn {
		case queue.TurnUser:
			mine++
		case queue.TurnAgent:
			theirs++
		}
	}
	return mine, theirs
}

// queueTags は一覧の行に付ける印
func queueTags(it queue.Item) string {
	tag := ""
	if it.Status != queue.StatusOpen {
		tag += " [" + it.Status + "]"
	}
	switch {
	case it.Turn == queue.TurnAgent:
		tag += " [AI 対応中]"
	case it.Turn == queue.TurnUser && len(it.Thread) > 0:
		tag += stRec.Render(" [AI から返事]")
	}
	if it.Delivery != nil && it.Delivery.State == queue.DeliveryUndelivered {
		tag += stWarn.Render(" 未配達")
	}
	return tag + noticeTag(it.Notice, " ")
}

// requeuedText は、Rex で動く org で、届かなかったものを送り直したときに出す文
const requeuedText = "待ち受けがもう一度知らせるように戻した"

// noticeTag は、Rex で動く org の届けについて、一覧の行に付ける印（未配達の印は、今までの場所で別に付ける）
func noticeTag(notice, sep string) string {
	switch notice {
	case queue.NoticeUnread:
		return stWarn.Render(sep + "司令塔が未読")
	case queue.NoticeQueued:
		return stMuted.Render(sep + "知らせる前")
	}
	return ""
}

// deliveryLines は、項目の届けについて詳細に出す行
func deliveryLines(it queue.Item) []string {
	d := it.Delivery
	if d == nil {
		return nil
	}
	switch {
	case d.State == queue.DeliveryUndelivered:
		return []string{stWarn.Render("届いていない: " + d.Error + "（d で送り直す）")}
	case it.Notice == queue.NoticeUnread:
		return []string{stWarn.Render(fmt.Sprintf("司令塔に知らせたが、まだ読まれていない（知らせ %d 回 · 最後は %s）", d.Attempts, d.At.Local().Format("15:04")))}
	case it.Notice == queue.NoticeQueued:
		return []string{stMuted.Render("司令塔には、待ち受け（hcq wait）がこれから知らせる")}
	}
	return nil
}

func priLabel(p string) string {
	st := lipgloss.NewStyle().Bold(true)
	if c, ok := priColors[p]; ok {
		st = st.Foreground(c)
	}
	return st.Render(p)
}

// queueRows はキューの一覧。ダッシュボードでは 1 項目 1 行、タブの並びでは 2 行で出す
func (m Model) queueRows(w int, compact bool) (entries [][]string, sel int) {
	sel = -1
	focused := m.focus == paneQueue
	orgW := 0
	if m.org == "" {
		for _, it := range m.items {
			orgW = max(orgW, lipgloss.Width(it.Org))
		}
		orgW = min(orgW, 12)
	}
	for i, it := range m.items {
		isSel := it.Org == m.selOrg && it.ID == m.selID
		it = it.Printable()
		if isSel {
			sel = i
		}
		dim := it.Status != queue.StatusOpen || it.Turn == queue.TurnAgent
		tags := queueTags(it)
		// 1 項目 2 行（または 1 行）で出すので、title に改行が残っていたら空白にする
		title := strings.Join(strings.Fields(it.Title), " ")
		styleTitle := func(s string) string {
			switch {
			case isSel && focused:
				return stSel.Render(s)
			case isSel:
				return stBold.Render(s)
			case dim:
				return stMuted.Render(s)
			}
			return s
		}
		if compact {
			meta := " " + priLabel(it.Priority) + " "
			if orgW > 0 {
				meta += pad(truncate(it.Org, orgW), orgW) + " "
			}
			meta += typeStyle(it.Type).Render(pad(it.Type, 11)) + " "
			room := max(4, w-lipgloss.Width(meta)-lipgloss.Width(tags))
			entries = append(entries, []string{meta + styleTitle(truncate(title, room)) + tags})
			continue
		}
		meta := fmt.Sprintf("%s %s · %s%s", priLabel(it.Priority), it.Type, it.Area, tags)
		if m.org == "" {
			meta = fmt.Sprintf("%s %s · %s · %s%s", priLabel(it.Priority), it.Org, it.Type, it.Area, tags)
		}
		entries = append(entries, []string{meta, styleTitle(truncate(title, w-2))})
	}
	return entries, sel
}

// queueEmpty は一覧が空のときの文
func (m Model) queueEmpty() string {
	if m.noQueue() {
		return "この org はキューを使っていない"
	}
	return "キューは空です"
}

// detailView はキューの項目の詳細。w の幅で折り返し、m.scroll から h 行を返す
func (m Model) detailView(w, h int) string {
	it := m.detail
	if it == nil {
		if m.noQueue() {
			return stMuted.Render("この org はキューを使っていない（queue/ が無い）")
		}
		return stMuted.Render("項目を選んでください")
	}
	shown, body := it.Printable(), plain.Block(m.body)
	it = &shown
	wrap := lipgloss.NewStyle().Width(w)
	var b []string
	add := func(s string) { b = append(b, wrap.Render(s)) }
	from := it.From
	if from == "" {
		from = "（なし）"
	}
	add(stMuted.Render(fmt.Sprintf("%s %s · %s · %s · from %s · %s", it.Priority, it.Org, it.Type, it.Area, from, it.CreatedAt.Local().Format("01/02 15:04"))))
	add(stBold.Render(it.Title))
	if it.Summary != "" {
		add(it.Summary)
	}
	// 本文などに出る terminal の ID（t96 など）を、エージェントの区画の名前に引く
	texts := []string{it.Title, it.Summary, it.Copy, body}
	for _, e := range it.Thread {
		texts = append(texts, e.Text)
	}
	if refs := m.agentRefs(texts...); refs != "" {
		add(stMuted.Render("terminal: " + refs))
	}
	if a := it.Answer; a != nil {
		s := "回答: " + a.Action
		if a.Choice != "" {
			s += " " + a.Choice
		}
		if a.ByAgent() {
			s += "（エージェントが記録）"
		}
		if a.Comment != "" {
			s += " — " + a.Comment
		}
		add(stOK.Render(s))
	}
	for _, l := range deliveryLines(*it) {
		add(l)
	}
	if len(it.Thread) > 0 {
		add("")
		add(stBold.Render("やり取り"))
		for _, e := range it.Thread {
			who := "あなた"
			if e.Role == queue.RoleAgent {
				who = e.From
				if who == "" {
					who = it.From
				}
				if who == "" {
					who = "AI"
				}
			}
			head := fmt.Sprintf("%s  %s", who, e.At.Local().Format("01/02 15:04"))
			if len(e.Changed) > 0 {
				head += "（" + changedLabel(e.Changed) + "を直した）"
			}
			add("  " + stMuted.Render(head))
			add(indent(e.Text, "    "))
		}
		if it.Turn == queue.TurnAgent {
			add("  " + stMuted.Render("AI 対応中（返事を待っている）"))
		}
		add("")
	}
	if it.Brain {
		add(stMuted.Render("[brain の印あり]"))
	}
	for i, o := range it.Options {
		s := fmt.Sprintf("[%d] %s: %s", i+1, o.Key, o.Label)
		if o.Recommended {
			s = stRec.Render(s + "（推奨）")
		}
		if p := it.BrainPrediction; p != nil && p.Choice == o.Key {
			s += stMuted.Render("（brain 予測: " + p.Why + "）")
		}
		add(s)
	}
	if it.Copy != "" {
		add("")
		add(stBold.Render("コマンド・文案（y でコピー）"))
		add(it.Copy)
	}
	if strings.TrimSpace(body) != "" {
		add("")
		add(body)
	}
	if len(it.Evidence) > 0 {
		add("")
		add(stBold.Render("証跡（o で開く）: ") + strings.Join(it.Evidence, ", "))
	}
	if len(it.Links) > 0 {
		add(stBold.Render("リンク（l で開く）:"))
		for _, l := range it.Links {
			add("  " + l)
		}
	}
	if d := m.drafts[itemKey(it.Org, it.ID)]; d != "" {
		add("")
		add(stMuted.Render("下書き: ") + d)
	}
	if it.Status == queue.StatusOpen {
		var keys []string
		if it.Type == "decision" {
			keys = append(keys, "1〜9 選ぶ")
		}
		if a := queue.PrimaryAction(it.Type); a != "" {
			keys = append(keys, "a "+a)
		}
		if a := queue.NegativeAction(it.Type); a != "" {
			keys = append(keys, "r "+a)
		}
		keys = append(keys, "m AI に返す", "c コメント", "s 後回し")
		add("")
		add(stMuted.Render(strings.Join(keys, " · ")))
	}
	return m.window(b, h)
}

// window は詳細の行を m.scroll から h 行だけ返す。末尾を越えて下げたときは、最後の h 行を返す
func (m Model) window(blocks []string, h int) string {
	lines := strings.Split(strings.Join(blocks, "\n"), "\n")
	start := scrollStart(m.scroll, len(lines), h)
	end := min(len(lines), start+h)
	return strings.Join(lines[start:end], "\n")
}

var changedNames = map[string]string{
	"summary": "要約", "options": "選択肢", "recommend": "推奨", "body": "本文", "evidence": "証跡", "links": "リンク",
}

// changedLabel は AI の返事で直した項目を日本語でつなぐ
func changedLabel(changed []string) string {
	var out []string
	for _, c := range changed {
		if n, ok := changedNames[c]; ok {
			out = append(out, n)
		} else {
			out = append(out, c)
		}
	}
	return strings.Join(out, "・")
}

// indent は各行の頭に prefix を付ける
func indent(s, prefix string) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	for i, l := range lines {
		lines[i] = prefix + l
	}
	return strings.Join(lines, "\n")
}
