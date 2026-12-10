package overview

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/inari111/hcq/internal/hc"
	"github.com/inari111/hcq/internal/queue"
	"github.com/inari111/hcq/internal/request"
)

// ボードの列
const (
	ColumnYourTurn = "your-turn" // あなたの番
	ColumnCheck    = "check"     // 要確認
	ColumnWorking  = "working"   // 作業中
	ColumnDone     = "done"      // 完了
)

// カードの種類
const (
	KindRequest = "request" // 依頼
	KindItem    = "item"    // どの依頼にも紐づいていない、キューの項目
	KindChild   = "child"   // どの依頼にも紐づいていない、動いている子
	KindOrg     = "org"     // 待ち受け（hcq wait）が動いていない org
)

// 要確認のカードに出す「すること」
const (
	ActionRedeliver       = "redeliver"        // 送り直す
	ActionResumeCommander = "resume-commander" // 司令塔のタブを開いて、ターンを 1 つ進める
	ActionCheckCommander  = "check-commander"  // 司令塔のタブを開いて、進み具合を確かめる
	ActionReissue         = "reissue"          // 司令塔に、項目を出し直してもらう
	ActionAnswerChild     = "answer-child"     // 子のタブを開いて、答える
	ActionCloseChild      = "close-child"      // 要らなければ、子のタブを閉じる
	ActionTellRecipient   = "tell-recipient"   // 届け先のタブを開いて、項目を読むよう伝える
)

// DoneWithin は、終わった依頼と項目を「完了」の列に出す期間。過ぎたものは、件数だけ出す
const DoneWithin = 7 * 24 * time.Hour

// ActionLabel は、すること を画面に出す語にする
func ActionLabel(a string) string {
	switch a {
	case ActionRedeliver:
		return "送り直す"
	case ActionResumeCommander:
		return "司令塔のタブを開いて、ターンを 1 つ進める"
	case ActionCheckCommander:
		return "司令塔のタブを開いて、進み具合を確かめる"
	case ActionReissue:
		return "司令塔に、項目を出し直してもらう"
	case ActionAnswerChild:
		return "子のタブを開いて、答える"
	case ActionCloseChild:
		return "要らなければ、タブを閉じる"
	case ActionTellRecipient:
		return "届け先のタブを開いて、項目を読むよう伝える"
	}
	return ""
}

// Child は、ボードが子から読む 4 つ（名前・動いているか・状態・状態が変わった時刻）。
// 子の読み先を hc から Rex に替えても、この 4 つは埋まる。ほかの欄を読むと、読み先を替えたときに決まりが変わる
type Child struct {
	Name     string    `json:"name"`
	Live     bool      `json:"live"`
	Status   string    `json:"status,omitempty"` // hc は working・done・blocked・error、Rex は working・done・idle・blocked。報告が無ければ空
	StatusAt time.Time `json:"status_at,omitzero"`
}

func childOf(t hc.Terminal) Child {
	return Child{Name: t.Name, Live: t.Live(), Status: t.Status, StatusAt: t.StatusAt()}
}

// WaitingItem は、依頼のカードに出す、あなたを待っている項目
type WaitingItem struct {
	ID       string `json:"id"`
	Priority string `json:"priority"`
	Type     string `json:"type"`
	Title    string `json:"title"`
	Snoozed  bool   `json:"snoozed,omitzero"`
}

// Card は、ボードのカード 1 枚
type Card struct {
	Kind        string        `json:"kind"`
	Org         string        `json:"org"`
	ID          string        `json:"id"` // 依頼と項目は id、子は名前、待ち受けが動いていない org のカードは org の名前
	Title       string        `json:"title"`
	Column      string        `json:"column"`
	Folded      bool          `json:"folded,omitzero"`        // 後回しにしたもの。「あなたの番」の列の下に畳む
	Reason      string        `json:"reason,omitempty"`       // その列に入れた理由か、今の様子（1 行）
	Action      string        `json:"action,omitempty"`       // すること（要確認のカード）
	ActionLabel string        `json:"action_label,omitempty"` // すること を画面に出す語
	At          time.Time     `json:"at,omitzero"`            // カードに出す時刻
	Priority    string        `json:"priority,omitempty"`     // 項目の優先度。依頼では、待っている項目のうち最も高いもの
	Type        string        `json:"type,omitempty"`         // 項目の種類
	Dropped     bool          `json:"dropped,omitzero"`       // 取り下げた依頼
	Waiting     []WaitingItem `json:"waiting,omitempty"`      // 依頼の、あなたを待っている項目
	Children    []Child       `json:"children,omitempty"`     // 依頼の子。子のカードでは、その子
	Request     *RequestView  `json:"-"`                      // 依頼の記録。web は、プランの進み具合を足して request として出す
}

// UnlinkedChild は、どの依頼にも紐づいていない子と、その org。
// org は、子を読んだ org から決める。hc のラベルは、hc get に失敗した子では空になる
type UnlinkedChild struct {
	Org string
	hc.Terminal
}

// KanbanInput は、ボードのカードを決める材料。ファイルも時計も読まないので、表の形のテストで決まりを確かめられる
type KanbanInput struct {
	Requests []RequestView // 依頼（閉じたものも含む）。紐づいた項目と子が入っている
	Items    []queue.Item  // キューの項目（回答済み・閉じたものも含む）
	Unlinked []UnlinkedChild
	// ChildErrors は、子を読めなかった org と、その理由。ここにある org では、依頼の 6 と 8 を当てない。
	// 途中まで読めた子で判定すると、読めなかった子の分を見落とす
	ChildErrors map[string]string
	WaitStopped []string // 待ち受け（hcq wait）が動いていない、Rex で動く org
	Now         time.Time
}

// Kanban は、ボードに出すもの
type Kanban struct {
	Cards       []Card            `json:"cards"`       // 列の順（あなたの番・要確認・作業中・完了）に並べてある
	HiddenDone  int               `json:"hidden_done"` // 終わってから DoneWithin を過ぎたので出していない、依頼と項目の数
	ChildErrors map[string]string `json:"child_errors,omitempty"`
}

type itemKey struct{ org, id string }

// BuildKanban は、カードの列を design.md の「列を決める決まり」の表のとおりに決める。
// 依頼・項目・子の表は、それぞれ上から順に当て、最初に当たった列に入れる
func BuildKanban(in KanbanInput) Kanban {
	k := Kanban{Cards: []Card{}, ChildErrors: in.ChildErrors}
	// 紐づけは、閉じた依頼と出さない依頼も含めて見る。含めないと、古い依頼の済んだ項目が 1 枚ずつ完了の列に出てくる
	linkedActive, linkedClosed := map[itemKey]bool{}, map[itemKey]bool{}
	for _, v := range in.Requests {
		for _, id := range v.Request.Items {
			if v.Active() {
				linkedActive[itemKey{v.Org, id}] = true
			} else {
				linkedClosed[itemKey{v.Org, id}] = true
			}
		}
	}
	for _, v := range in.Requests {
		if c, ok := requestCard(v, in); ok {
			k.Cards = append(k.Cards, c)
		} else {
			k.HiddenDone++
		}
	}
	for _, it := range in.Items {
		key := itemKey{it.Org, it.ID}
		// 閉じた依頼のカードは完了の列にあるので、まだ何かが要る項目をその中に入れると、ボードから見えなくなる
		if linkedActive[key] || linkedClosed[key] && !needsAttention(it, in.Now) {
			continue
		}
		if c, ok := itemCard(it, in.Now); ok {
			k.Cards = append(k.Cards, c)
		} else {
			k.HiddenDone++
		}
	}
	for _, u := range in.Unlinked {
		if c, ok := childCard(u); ok {
			k.Cards = append(k.Cards, c)
		}
	}
	for _, org := range in.WaitStopped {
		if c, ok := orgCard(org, in); ok {
			k.Cards = append(k.Cards, c)
		}
	}
	for i := range k.Cards {
		k.Cards[i].ActionLabel = ActionLabel(k.Cards[i].Action)
	}
	sortCards(k.Cards)
	return k
}

// requestCard は、依頼のカードを作る。出さない（閉じてから DoneWithin を過ぎた）ときは false
func requestCard(v RequestView, in KanbanInput) (Card, bool) {
	now := in.Now
	c := Card{Kind: KindRequest, Org: v.Org, ID: v.ID, Title: v.Title, At: v.UpdatedAt, Dropped: v.State == request.StateDropped, Request: &v}
	for _, t := range v.Children {
		c.Children = append(c.Children, childOf(t))
	}
	if !v.Active() {
		// 閉じた依頼には、待っている項目を出さない。紐づいた項目がまだ開いていれば、その項目は自分のカードに出る（決め 4）
		switch {
		case v.Notice == queue.NoticeUndelivered:
			c.Column, c.Action, c.Reason = ColumnCheck, ActionRedeliver, "閉じた知らせが、司令塔に届いていない"
		// pending の Stuck は、知らせる前のまま StuckAfter がたったか。知らせたが未読（announced）は、まだ進んでいるとみる（決め 1）
		case v.Notice == queue.NoticeQueued && v.Stuck(now):
			c.Column, c.Action, c.Reason = ColumnCheck, ActionResumeCommander, "閉じた知らせを、待ち受けが 5 分以上知らせていない"
		case now.Sub(v.UpdatedAt) > DoneWithin:
			return Card{}, false
		default:
			c.Column, c.Reason = ColumnDone, closeNoticeNote(v)
		}
		return c, true
	}
	c.Waiting = waitingOf(v.Items, now)
	c.Priority = topPriority(c.Waiting)
	childOK := in.ChildErrors[v.Org] == ""
	view := request.View(v.Request, request.ViewInput{Children: v.Children, HCOK: childOK,
		UserTurn: UserTurn(v.Items), Unanswered: Unanswered(v.Items), Now: now})
	switch {
	case view == request.ViewYourTurn:
		// 4 と 5。後回しにしていない項目が 1 つでもあれば、畳まない
		c.Column = ColumnYourTurn
		c.Folded = !slices.ContainsFunc(c.Waiting, func(w WaitingItem) bool { return !w.Snoozed })
	case view == request.ViewStale:
		c.Column, c.Action, c.Reason = ColumnCheck, ActionCheckCommander, "動いている子が無く、2 時間以上更新が無い"
	case view == request.ViewNoUnanswered:
		c.Column, c.Action, c.Reason = ColumnCheck, ActionReissue, "ユーザー待ちなのに、未回答の項目が無い"
	case childOK && len(stoppedChildren(c.Children)) > 0:
		c.Column, c.Action = ColumnCheck, ActionAnswerChild
		c.Reason = "子が止まっている（" + strings.Join(stoppedChildren(c.Children), "、") + "）"
	default:
		if reason, action := stuckSummary(v.Items, now); action != "" {
			c.Column, c.Action, c.Reason = ColumnCheck, action, reason
		} else {
			c.Column, c.Reason = ColumnWorking, requestProgressNote(v.Items)
		}
	}
	return c, true
}

// closeNoticeNote は、閉じた知らせがまだ届いていない依頼の、完了の列に出す 1 行
func closeNoticeNote(v RequestView) string {
	switch {
	case v.Notice == queue.NoticeUnread && v.Delivery != nil:
		return fmt.Sprintf("閉じた知らせを、司令塔がまだ読んでいない（知らせ %d 回）", v.Delivery.Attempts)
	case v.Notice == queue.NoticeQueued:
		return "閉じた知らせを、待ち受けがこれから知らせる"
	}
	return ""
}

// waitingOf は、紐づいた項目のうち、あなたの番のもの（後回しにしたものも）を返す
func waitingOf(items []queue.Item, now time.Time) []WaitingItem {
	var out []WaitingItem
	for _, it := range items {
		if it.Status == queue.StatusOpen && it.Turn == queue.TurnUser {
			out = append(out, WaitingItem{ID: it.ID, Priority: it.Priority, Type: it.Type, Title: it.Title, Snoozed: it.Snoozed(now)})
		}
	}
	return out
}

// topPriority は、待っている項目のうち最も高い優先度を返す。後回しにしていない項目を先に見る
func topPriority(ws []WaitingItem) string {
	best := ""
	for _, snoozed := range []bool{false, true} {
		for _, w := range ws {
			if w.Snoozed == snoozed && (best == "" || priorityRank(w.Priority) < priorityRank(best)) {
				best = w.Priority
			}
		}
		if best != "" {
			return best
		}
	}
	return best
}

// stoppedChildren は、動いている子のうち、止まっているもの（blocked か error）を「名前 が 状態」で返す。
// Rex の done と idle は、ターンが終わって次の指示を待っているだけなので、止まっているとはみない
func stoppedChildren(cs []Child) []string {
	var out []string
	for _, ch := range cs {
		if ch.Live && (ch.Status == "blocked" || ch.Status == "error") {
			out = append(out, ch.Name+" が "+ch.Status)
		}
	}
	return out
}

// stuckAction は、項目の届け（回答か打ち返し）が進んでいないときに、すること を返す。進んでいるか、届けが無ければ空。
// 知らせたが司令塔がまだ読んでいない届け（unread）は、進んでいるとみる。待ち受けが 3 回知らせて読まれなければ、undelivered になる（決め 1）
func stuckAction(it queue.Item, now time.Time) string {
	switch it.Notice {
	case queue.NoticeUndelivered:
		return ActionRedeliver
	case queue.NoticeUnwatched:
		return ActionTellRecipient
	case queue.NoticeQueued:
		if it.Delivery != nil && it.Delivery.Stuck(now) {
			return ActionResumeCommander
		}
	}
	return ""
}

// needsAttention は、閉じた依頼に紐づいた項目でも、項目のカードにして見せるものかを返す（決め 4）
func needsAttention(it queue.Item, now time.Time) bool {
	return it.Status == queue.StatusOpen || stuckAction(it, now) != ""
}

// deliveryNoun は、項目の届けが運ぶものの名前。開いた項目の届けは打ち返し、回答済みの項目の届けは回答
func deliveryNoun(it queue.Item) string {
	if it.Status == queue.StatusOpen {
		return "打ち返し"
	}
	return "回答"
}

// stuckReason は、届けが進んでいない項目 1 つの理由
func stuckReason(it queue.Item, action string) string {
	switch action {
	case ActionRedeliver:
		return deliveryNoun(it) + "が、司令塔に届いていない"
	case ActionTellRecipient:
		return "届け先（" + it.From + "）が org と違うので、待ち受けが知らせない"
	}
	return deliveryNoun(it) + "を、待ち受けが 5 分以上知らせていない"
}

// stuckSummary は、依頼に紐づいた項目のうち、届けが進んでいないものから すること を 1 つ選び、理由と合わせて返す（依頼の 9）。
// すること は、あなたがすぐできるもの（送り直す）を先にする。理由の件数と名前は、その すること で片付く項目だけから作る
func stuckSummary(items []queue.Item, now time.Time) (reason, action string) {
	for _, it := range items {
		if a := stuckAction(it, now); a != "" && (action == "" || actionRank(a) < actionRank(action)) {
			action = a
		}
	}
	if action == "" {
		return "", ""
	}
	var hit []queue.Item
	for _, it := range items {
		if stuckAction(it, now) == action {
			hit = append(hit, it)
		}
	}
	if action == ActionTellRecipient {
		// すること は届け先のタブを開くことなので、どの届け先かを出す
		var to []string
		for _, it := range hit {
			if !slices.Contains(to, it.From) {
				to = append(to, it.From)
			}
		}
		return fmt.Sprintf("届け先（%s）が org と違う項目があり、待ち受けが知らせない（%d 件）", strings.Join(to, "・"), len(hit)), action
	}
	noun := deliveryNoun(hit[0])
	if slices.ContainsFunc(hit, func(it queue.Item) bool { return deliveryNoun(it) != noun }) {
		noun = "回答・打ち返し"
	}
	if action == ActionRedeliver {
		return fmt.Sprintf("%sが、司令塔に届いていない（%d 件）", noun, len(hit)), action
	}
	return fmt.Sprintf("%sを、待ち受けが 5 分以上知らせていない（%d 件）", noun, len(hit)), action
}

func actionRank(a string) int {
	return slices.Index([]string{ActionRedeliver, ActionTellRecipient, ActionResumeCommander}, a)
}

// progressNote は、作業中の項目の今の様子を 1 行にする
func progressNote(it queue.Item) string {
	switch {
	case it.Notice == queue.NoticeUnread && it.Delivery != nil:
		return fmt.Sprintf("%sを知らせたが、司令塔がまだ読んでいない（知らせ %d 回）", deliveryNoun(it), it.Delivery.Attempts)
	case it.Notice == queue.NoticeQueued:
		return deliveryNoun(it) + "を、待ち受けがこれから知らせる"
	case it.Status == queue.StatusOpen:
		return "打ち返しに、AI が返事を書いている"
	case it.Delivery != nil && it.Delivery.State == queue.DeliveryPending:
		return "回答を送っている"
	}
	return "回答を届けた。AI が処理している"
}

// requestProgressNote は、作業中の依頼のカードに出す 1 行。紐づいた項目のうち、司令塔がまだ読んでいないもの、
// 待ち受けがこれから知らせるもの、AI が返事を書いているものの順に、最初に当たったものを出す
func requestProgressNote(items []queue.Item) string {
	for _, match := range []func(queue.Item) bool{
		func(it queue.Item) bool { return it.Notice == queue.NoticeUnread },
		func(it queue.Item) bool { return it.Notice == queue.NoticeQueued },
		func(it queue.Item) bool { return it.Status == queue.StatusOpen && it.Turn == queue.TurnAgent },
	} {
		if i := slices.IndexFunc(items, match); i >= 0 {
			return progressNote(items[i])
		}
	}
	return ""
}

// itemCard は、どの依頼にも紐づいていない項目のカードを作る。出さない（終わってから DoneWithin を過ぎた）ときは false
func itemCard(it queue.Item, now time.Time) (Card, bool) {
	c := Card{Kind: KindItem, Org: it.Org, ID: it.ID, Title: it.Title, Priority: it.Priority, Type: it.Type, At: itemAt(it)}
	stuck := func(action string) {
		c.Column, c.Action, c.Reason = ColumnCheck, action, stuckReason(it, action)
	}
	switch {
	case it.Status == queue.StatusOpen && it.Turn == queue.TurnAgent:
		// 1。打ち返しが届いていなければ、回答と同じに要確認（決め 2）
		if a := stuckAction(it, now); a != "" {
			stuck(a)
		} else {
			c.Column, c.Reason = ColumnWorking, progressNote(it)
		}
	case it.Status == queue.StatusOpen:
		c.Column, c.Folded = ColumnYourTurn, it.Snoozed(now)
		if n := len(it.Thread); n > 0 && it.Thread[n-1].Role == queue.RoleAgent {
			c.Reason = "AI から返事が来た"
		}
	case it.Status == queue.StatusAnswered && stuckAction(it, now) != "":
		stuck(stuckAction(it, now))
	case it.Status == queue.StatusAnswered && it.From != "":
		c.Column, c.Reason = ColumnWorking, progressNote(it)
	case now.Sub(itemDoneAt(it)) > DoneWithin:
		return Card{}, false
	default:
		c.Column = ColumnDone
	}
	return c, true
}

// itemAt は、項目のカードに出す時刻。開いた項目はやり取りの最後か作った時刻、終わった項目は回答した時刻
func itemAt(it queue.Item) time.Time {
	if it.Status == queue.StatusOpen {
		if n := len(it.Thread); n > 0 {
			return it.Thread[n-1].At
		}
		return it.CreatedAt
	}
	return itemDoneAt(it)
}

// itemDoneAt は、項目が終わった時刻。項目には閉じた時刻の記録が無いので、回答した時刻を使う（決め 3）。
// 回答の記録も無いもの（手で書き換えたもの）は、作った時刻を使う
func itemDoneAt(it queue.Item) time.Time {
	if it.Answer != nil {
		return it.Answer.At
	}
	return it.CreatedAt
}

// childCard は、どの依頼にも紐づいていない子のカードを作る。終わった子は出さない
func childCard(u UnlinkedChild) (Card, bool) {
	ch := childOf(u.Terminal)
	if !ch.Live {
		return Card{}, false
	}
	c := Card{Kind: KindChild, Org: u.Org, ID: ch.Name, Title: cmp.Or(ch.Name, "名前の無い子"), At: ch.StatusAt, Children: []Child{ch}}
	switch ch.Status {
	case "working":
		c.Column, c.Reason = ColumnWorking, "依頼に紐づいていない子が動いている"
	case "":
		c.Column, c.Action, c.Reason = ColumnCheck, ActionCloseChild, "依頼に紐づいていない子が残っている（状態の報告なし）"
	default:
		c.Column, c.Action, c.Reason = ColumnCheck, ActionCloseChild, "依頼に紐づいていない子が残っている（状態は "+ch.Status+"）"
	}
	return c, true
}

// orgCard は、待ち受けが動いていない org のカードを作る。司令塔がまだ読んでいない届け（知らせる前か、知らせたが未読）が
// StuckAfter より前から残っているときだけ出す（決め 5）。待ち受けは、司令塔に知らせると終わり、そのターンが終わると起動し直す。
// そのため、ふつうのターンの途中でも数秒は動いていない。残っている届けで絞らないと、回答のたびにカードが出る
func orgCard(org string, in KanbanInput) (Card, bool) {
	var since time.Time
	waiting := func(notice string, d *queue.Delivery) {
		if d == nil || (notice != queue.NoticeQueued && notice != queue.NoticeUnread) || in.Now.Sub(d.At) < queue.StuckAfter {
			return
		}
		if since.IsZero() || d.At.Before(since) {
			since = d.At
		}
	}
	for _, it := range in.Items {
		if it.Org == org {
			waiting(it.Notice, it.Delivery)
		}
	}
	for _, v := range in.Requests {
		if v.Org == org && v.Delivery != nil {
			waiting(v.Notice, &queue.Delivery{State: v.Delivery.State, Attempts: v.Delivery.Attempts, At: v.Delivery.At})
		}
	}
	if since.IsZero() {
		return Card{}, false
	}
	return Card{Kind: KindOrg, Org: org, ID: org, Title: "待ち受け（hcq wait）が動いていない", Column: ColumnCheck,
		Action: ActionResumeCommander, Reason: "回答が、司令塔に届かない。司令塔がまだ読んでいない届けが、5 分以上残っている", At: since}, true
}

// sortCards は、カードを列の順に並べる。あなたの番は、優先度の高い順、同じなら長く待っている順にし、後回しは最後にする。
// ほかの列は新しい順にする。要確認では、待ち受けが動いていない org のカードを先にする。その org の届けが全部止まるため
func sortCards(cs []Card) {
	slices.SortStableFunc(cs, func(a, b Card) int {
		if c := cmp.Compare(columnRank(a.Column), columnRank(b.Column)); c != 0 {
			return c
		}
		if a.Folded != b.Folded {
			if a.Folded {
				return 1
			}
			return -1
		}
		if a.Column == ColumnYourTurn {
			if c := cmp.Compare(priorityRank(a.Priority), priorityRank(b.Priority)); c != 0 {
				return c
			}
			if c := a.At.Compare(b.At); c != 0 {
				return c
			}
		} else {
			if c := cmp.Compare(kindRank(a.Kind), kindRank(b.Kind)); c != 0 {
				return c
			}
			if c := b.At.Compare(a.At); c != 0 {
				return c
			}
		}
		return cmp.Or(cmp.Compare(a.Org, b.Org), cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.ID, b.ID))
	})
}

func columnRank(col string) int {
	return slices.Index([]string{ColumnYourTurn, ColumnCheck, ColumnWorking, ColumnDone}, col)
}

func kindRank(kind string) int {
	if kind == KindOrg {
		return 0
	}
	return 1
}

// priorityRank は、優先度を高い順の番号にする。分からない値は最後
func priorityRank(p string) int {
	if i := slices.Index([]string{"P0", "P1", "P2", "P3"}, p); i >= 0 {
		return i
	}
	return 4
}

// LoadKanban は、ボードに出すものを読んで、列を決める。org が空なら、一覧に載る全 org をまとめる。
// 依頼は閉じたものも、項目は回答済み・閉じたものも読む。完了の列に出すものと、閉じた依頼に紐づいた項目を見分けるため。
// 子は、依頼の記録がある org ごとに読む（Rex で動く org は Rex から、ほかの org は hc から）。
// 読めなかった org は ChildErrors に入れ、ほかの org とカードは返す
func (s *Source) LoadKanban(ctx context.Context, org string) (Kanban, error) {
	orgs := []string{org}
	if org == "" {
		var err error
		if orgs, err = s.Queues.Orgs(); err != nil {
			return Kanban{}, err
		}
	}
	in := KanbanInput{ChildErrors: map[string]string{}, WaitStopped: s.Queues.WaitStopped(org), Now: s.now()}
	for _, o := range orgs {
		if _, err := s.Queues.RequestsDir(o); err == nil {
			b, err := s.LoadRequests(ctx, o, true)
			if err != nil {
				return Kanban{}, err
			}
			in.Requests = append(in.Requests, b.Requests...)
			for _, t := range b.Unlinked {
				in.Unlinked = append(in.Unlinked, UnlinkedChild{Org: o, Terminal: t})
			}
			// 1 つの org の子は、hc か Rex の片方からだけ読むので、理由はどちらか 1 つにだけ入る
			if e := cmp.Or(b.HCError, b.RexError); e != "" {
				in.ChildErrors[o] = e
			}
		}
		// キューの無い org（依頼の記録だけ）では空。org がどちらも無ければ ErrNoQueue
		items, err := s.Queues.List(o, queue.Filter{All: true})
		if err != nil {
			return Kanban{}, err
		}
		in.Items = append(in.Items, items...)
	}
	return BuildKanban(in), nil
}
