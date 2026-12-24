package overview

import (
	"slices"
	"strings"
	"time"

	"github.com/inari111/hcq/internal/hc"
	"github.com/inari111/hcq/internal/queue"
	"github.com/inari111/hcq/internal/request"
)

// タイムラインの出来事の種類
const (
	EventCreated  = "created"  // 依頼を作った
	EventNote     = "note"     // 依頼のメモ（hcq req set --note。ユーザーが閉じたときのメモも）
	EventNotified = "notified" // ユーザーが閉じたことを司令塔に知らせた（知らせられなかった）
	EventItem     = "item"     // 紐づいたキューの項目が出た
	EventComment  = "comment"  // ユーザーが AI に打ち返した
	EventReply    = "reply"    // AI の返事
	EventAnswer   = "answer"   // ユーザーが回答した
	EventChild    = "child"    // 子が今の状態になった
)

// Event はタイムラインの 1 行
type Event struct {
	At   time.Time `json:"at"`
	Kind string    `json:"kind"`
	Who  string    `json:"who,omitempty"`  // 誰の出来事か（子・返事をした terminal の名前、あなた）
	Text string    `json:"text"`           // 1 行に出す中身
	Item string    `json:"item,omitempty"` // キューの項目の出来事なら、その項目の id
	Ref  string    `json:"ref,omitempty"`  // キューの項目の出来事なら、その項目の題
	Warn bool      `json:"warn,omitempty"` // 届いていないなど、気づいてほしいもの
}

// Timeline は依頼の出来事を新しい順に並べる。新しい保存場所は使わず、すでにある記録の時刻だけから作る
//
//   - 依頼: 作った時刻、メモ、閉じたことを司令塔に知らせた時刻
//   - 紐づいたキューの項目: 出た時刻、やり取り（打ち返しと AI の返事）、回答
//   - 子: 今の状態になった時刻（hc get の status_ms。履歴は hc に無いので 1 人 1 行。終わった子は読まないので出ない）
//
// 依頼の状態の移り変わりは記録に残っていないので出さない（状態は詳細の「状態」の行に出る）
func Timeline(r request.Request, items []queue.Item, children []hc.Terminal) []Event {
	ev := []Event{{At: r.CreatedAt, Kind: EventCreated, Text: "依頼を作った: " + oneLine(r.Title)}}
	for _, n := range r.Notes {
		ev = append(ev, Event{At: n.At, Kind: EventNote, Text: oneLine(n.Text)})
	}
	if d := r.Delivery; d != nil && !d.At.IsZero() {
		e := Event{At: d.At, Kind: EventNotified, Who: d.To}
		switch d.State {
		case request.DeliveryUndelivered:
			e.Text, e.Warn = "閉じたことを司令塔に知らせられなかった: "+oneLine(d.Error), true
		case request.DeliveryDelivered:
			e.Text = "閉じたことを司令塔に知らせた"
		case request.DeliveryAnnounced:
			e.Text, e.Warn = "閉じたことを司令塔に知らせたが、司令塔がまだ片付けていない", true
		default:
			e.Text = "閉じたことを司令塔に知らせている"
		}
		ev = append(ev, e)
	}
	for _, it := range items {
		ref := oneLine(it.Title)
		ev = append(ev, Event{At: it.CreatedAt, Kind: EventItem, Who: it.From, Item: it.ID, Ref: ref,
			Text: it.Priority + " " + it.Type + " を出した"})
		for _, t := range it.Thread {
			e := Event{At: t.At, Item: it.ID, Ref: ref, Text: oneLine(t.Text)}
			if t.Role == queue.RoleAgent {
				e.Kind, e.Who = EventReply, t.From
				if e.Who == "" {
					e.Who = it.From
				}
			} else {
				e.Kind, e.Who = EventComment, "あなた"
			}
			ev = append(ev, e)
		}
		if a := it.Answer; a != nil {
			ev = append(ev, answerEvent(it, *a, ref))
		}
	}
	for _, c := range children {
		at := c.StatusAt()
		if at.IsZero() || !c.Live() {
			continue
		}
		ev = append(ev, Event{At: at, Kind: EventChild, Who: c.Label(), Text: c.Status})
	}
	// 古い順に並べてから逆にする。同じ時刻のもの（閉じたメモと知らせ）は、足した順の逆（後に起きたほうが上）になる
	slices.SortStableFunc(ev, func(a, b Event) int { return a.At.Compare(b.At) })
	slices.Reverse(ev)
	return ev
}

// answerEvent は回答を 1 行にする。choose なら選んだ選択肢の文も添える
func answerEvent(it queue.Item, a queue.Answer, ref string) Event {
	s := a.Action
	if a.Choice != "" {
		s += " " + a.Choice
		for _, o := range it.Options {
			if o.Key == a.Choice && o.Label != "" {
				s += "（" + oneLine(o.Label) + "）"
			}
		}
	}
	e := Event{At: a.At, Kind: EventAnswer, Who: "あなた", Item: it.ID, Ref: ref}
	if a.ByAgent() {
		e.Who = "エージェント"
	}
	// 届いたかはコメントより前に置く（1 行に収まらずに切れても見えるように）
	if d := it.Delivery; d != nil {
		switch d.State {
		case queue.DeliveryUndelivered:
			s += " · 届いていない"
			e.Warn = true
		case queue.DeliveryNoTarget:
			s += " · 送り先なし"
		case queue.DeliveryAnnounced:
			s += " · 知らせたが、まだ読まれていない"
			e.Warn = true
		}
	}
	if a.Comment != "" {
		s += " — " + oneLine(a.Comment)
	}
	e.Text = s
	return e
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
