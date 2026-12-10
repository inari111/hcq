package overview

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/inari111/hcq/internal/hc"
	"github.com/inari111/hcq/internal/queue"
	"github.com/inari111/hcq/internal/request"
	"github.com/inari111/hcq/internal/rex"
)

// boardNow は、ボードの表のテストの今の時刻
var boardNow = time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

const day = 24 * time.Hour

// before は、今から d だけ前の時刻
func before(d time.Duration) time.Time { return boardNow.Add(-d) }

// item は acme の項目の作り物。acme の司令塔宛てで、作ってから 3 時間たった、あなたの番の decision。
// Turn と Notice は、本物では Store.read が記録から作る。ここでは行ごとに書く
func item(id string, opts ...func(*queue.Item)) queue.Item {
	it := queue.Item{ID: id, Org: "acme", Type: "decision", Priority: "P2", Area: "blog", From: "acme", Title: "項目 " + id,
		CreatedAt: before(3 * time.Hour), Status: queue.StatusOpen, Turn: queue.TurnUser}
	for _, o := range opts {
		o(&it)
	}
	return it
}

// answered は、項目に at に回答したことにする。届けは delivery で足す
func answered(at time.Time) func(*queue.Item) {
	return func(it *queue.Item) {
		it.Status, it.Turn = queue.StatusAnswered, ""
		it.Answer = &queue.Answer{Action: "choose", Choice: "A", Via: "web", At: at}
	}
}

// closedItem は、司令塔が回答を処理し終えた（hcq close）ことにする。閉じた項目は、届けの区分を出さない
func closedItem(it *queue.Item) { it.Status, it.Turn, it.Notice = queue.StatusClosed, "", "" }

// agentTurn は、あなたが打ち返して、AI の番になったことにする。届けは delivery で足す
func agentTurn(it *queue.Item) {
	it.Turn = queue.TurnAgent
	it.Thread = []queue.ThreadEntry{{Role: queue.RoleUser, Text: "差分を見せて", Via: "web", At: before(30 * time.Minute)}}
}

// agentReplied は、打ち返しに AI が返事をして、あなたの番に戻ったことにする
func agentReplied(it *queue.Item) {
	it.Thread = []queue.ThreadEntry{
		{Role: queue.RoleUser, Text: "差分を見せて", Via: "web", At: before(30 * time.Minute)},
		{Role: queue.RoleAgent, Text: "貼った", From: "acme", At: before(10 * time.Minute)},
	}
}

// delivery は、回答か打ち返しの届けを足す。notice は画面に出す区分（本物では Store.read が DeliveryNotice で作る）
func delivery(state, notice string, at time.Time, attempts int) func(*queue.Item) {
	return func(it *queue.Item) {
		it.Delivery = &queue.Delivery{State: state, Attempts: attempts, At: at}
		it.Notice = notice
	}
}

func from(name string) func(*queue.Item) { return func(it *queue.Item) { it.From = name } }

func priority(p string) func(*queue.Item) { return func(it *queue.Item) { it.Priority = p } }

func created(at time.Time) func(*queue.Item) { return func(it *queue.Item) { it.CreatedAt = at } }

func inOrg(org string) func(*queue.Item) { return func(it *queue.Item) { it.Org, it.From = org, org } }

// snoozed は、1 時間後まで後回しにしたことにする
func snoozed(it *queue.Item) { it.SnoozeUntil = new(boardNow.Add(time.Hour)) }

// snoozeEnded は、後回しの期限が過ぎたことにする
func snoozeEnded(it *queue.Item) { it.SnoozeUntil = new(before(time.Minute)) }

// reqView は acme の依頼の作り物。紐づいた項目と子は、行ごとに足す
func reqView(id, state string, updated time.Time, opts ...func(*RequestView)) RequestView {
	v := RequestView{Request: request.Request{ID: id, Org: "acme", Title: "依頼 " + id, State: state,
		CreatedAt: before(40 * day), UpdatedAt: updated}}
	for _, o := range opts {
		o(&v)
	}
	return v
}

// linked は、項目を依頼に紐づける（記録に書く id と、読んだ項目の両方）
func linked(items ...queue.Item) func(*RequestView) {
	return func(v *RequestView) {
		for _, it := range items {
			v.Request.Items = append(v.Request.Items, it.ID)
			v.Items = append(v.Items, it)
		}
	}
}

func kids(ts ...hc.Terminal) func(*RequestView) {
	return func(v *RequestView) { v.Children = append(v.Children, ts...) }
}

// closeNotice は、閉じたことを司令塔に知らせた届けを足す。notice は画面に出す区分（本物では Request.Notice が作る）
func closeNotice(state, notice string, at time.Time, attempts int) func(*RequestView) {
	return func(v *RequestView) {
		v.Delivery = &request.Delivery{To: "acme", State: state, Attempts: attempts, At: at}
		v.Notice = notice
	}
}

func liveChild(name, status string) hc.Terminal {
	return hc.Terminal{Address: "t-" + name, Name: name, State: "live", Status: status}
}

func finishedChild(name string) hc.Terminal {
	return hc.Terminal{Address: "t-" + name, Name: name, State: "finished"}
}

// cardOf は、ボードから、種類・org・id でカードを探す
func cardOf(k Kanban, kind, org, id string) (Card, bool) {
	i := slices.IndexFunc(k.Cards, func(c Card) bool { return c.Kind == kind && c.Org == org && c.ID == id })
	if i < 0 {
		return Card{}, false
	}
	return k.Cards[i], true
}

// 依頼のカードを、design.md の「列を決める決まり」の依頼の表の順に当てる
func TestKanbanRequestColumns(t *testing.T) {
	answeredUndelivered := item("i9", answered(before(time.Hour)), delivery(queue.DeliveryUndelivered, queue.NoticeUndelivered, before(time.Hour), 1))
	tests := []struct {
		name     string
		req      RequestView
		childErr bool   // acme の子を読めなかった
		column   string // 空なら、カードを出さない
		folded   bool
		action   string
	}{
		// 1. 閉じた。閉じた知らせが、司令塔に届いていない
		{name: "閉じた知らせが届かなかった",
			req:    reqView("r1", request.StateDone, before(time.Hour), closeNotice(request.DeliveryUndelivered, queue.NoticeUndelivered, before(time.Hour), 1)),
			column: ColumnCheck, action: ActionRedeliver},
		{name: "閉じた知らせを、待ち受けが 5 分知らせていない",
			req:    reqView("r1", request.StateDone, before(5*time.Minute), closeNotice(request.DeliveryPending, queue.NoticeQueued, before(5*time.Minute), 0)),
			column: ColumnCheck, action: ActionResumeCommander},
		{name: "閉じた知らせを、待ち受けがこれから知らせる",
			req:    reqView("r1", request.StateDone, before(4*time.Minute), closeNotice(request.DeliveryPending, queue.NoticeQueued, before(4*time.Minute), 0)),
			column: ColumnDone},
		{name: "閉じた知らせを 2 回知らせたが、まだ読まれていない（決め 1）",
			req:    reqView("r1", request.StateDone, before(20*time.Minute), closeNotice(request.DeliveryAnnounced, queue.NoticeUnread, before(5*time.Minute), 2)),
			column: ColumnDone},
		{name: "閉じた知らせが届かず、閉じてから 7 日を過ぎた（1 が 3 より先）",
			req:    reqView("r1", request.StateDone, before(10*day), closeNotice(request.DeliveryUndelivered, queue.NoticeUndelivered, before(10*day), 1)),
			column: ColumnCheck, action: ActionRedeliver},
		// 2. 閉じた。閉じてから 7 日以内
		{name: "閉じて、知らせが届いた",
			req:    reqView("r1", request.StateDone, before(6*day), closeNotice(request.DeliveryDelivered, "", before(6*day), 1)),
			column: ColumnDone},
		{name: "司令塔が done にした（知らせは要らない）", req: reqView("r1", request.StateDone, before(time.Hour)), column: ColumnDone},
		{name: "取り下げた", req: reqView("r1", request.StateDropped, before(day)), column: ColumnDone},
		{name: "閉じてから、ちょうど 7 日", req: reqView("r1", request.StateDone, before(7*day)), column: ColumnDone},
		// 3. 閉じた。閉じてから 7 日を過ぎた
		{name: "閉じてから 7 日を過ぎた", req: reqView("r1", request.StateDone, before(7*day+time.Second))},
		// 4. あなたの番の項目がある（後回しにしていないもの）
		{name: "作業中で、あなたの番の項目がある",
			req:    reqView("r1", request.StateWorking, before(time.Hour), linked(item("i1"))),
			column: ColumnYourTurn},
		{name: "ユーザー待ちで、あなたの番の項目がある",
			req:    reqView("r1", request.StateWaiting, before(time.Hour), linked(item("i1"))),
			column: ColumnYourTurn},
		{name: "後回しの項目と、後回しでない項目がある",
			req:    reqView("r1", request.StateWaiting, before(time.Hour), linked(item("i1", snoozed), item("i2"))),
			column: ColumnYourTurn},
		// 5. あなたの番の項目が、後回しにしたものだけ
		{name: "あなたの番の項目が、後回しにしたものだけ",
			req:    reqView("r1", request.StateWaiting, before(time.Hour), linked(item("i1", snoozed))),
			column: ColumnYourTurn, folded: true},
		// 6. 動いている子が無く、2 時間以上更新が無い
		{name: "子がいなくて、3 時間更新が無い",
			req:    reqView("r1", request.StateWorking, before(3*time.Hour)),
			column: ColumnCheck, action: ActionCheckCommander},
		{name: "子が終わっていて、ちょうど 2 時間更新が無い",
			req:    reqView("r1", request.StateWorking, before(2*time.Hour), kids(finishedChild("acme-old"))),
			column: ColumnCheck, action: ActionCheckCommander},
		{name: "子がいなくて、1 時間更新が無い", req: reqView("r1", request.StateWorking, before(time.Hour)), column: ColumnWorking},
		{name: "子が動いていて、3 時間更新が無い",
			req:    reqView("r1", request.StateWorking, before(3*time.Hour), kids(liveChild("acme-a", "working"))),
			column: ColumnWorking},
		{name: "子を読めない org で、3 時間更新が無い", req: reqView("r1", request.StateWorking, before(3*time.Hour)), childErr: true, column: ColumnWorking},
		// 6 は、今の「進行中」の表示と同じ判定（request.View）で、作業中の依頼だけに当てる
		{name: "ユーザー待ちで、紐づいた項目が無く、3 時間更新が無い（7 に当たる）",
			req:    reqView("r1", request.StateWaiting, before(3*time.Hour)),
			column: ColumnCheck, action: ActionReissue},
		{name: "ユーザー待ちで、打ち返しに AI が返事を書いていて、3 時間更新が無い",
			req:    reqView("r1", request.StateWaiting, before(3*time.Hour), linked(item("i1", agentTurn, delivery(queue.DeliveryDelivered, "", before(30*time.Minute), 1)))),
			column: ColumnWorking},
		// 7. ユーザー待ちなのに、未回答の項目が無い
		{name: "ユーザー待ちで、紐づいた項目が無い",
			req:    reqView("r1", request.StateWaiting, before(time.Hour)),
			column: ColumnCheck, action: ActionReissue},
		{name: "ユーザー待ちで、紐づいた項目が回答済みだけ",
			req:    reqView("r1", request.StateWaiting, before(time.Hour), linked(item("i1", answered(before(time.Hour)), delivery(queue.DeliveryDelivered, "", before(time.Hour), 1)))),
			column: ColumnCheck, action: ActionReissue},
		// 8. 動いている子のどれかが、blocked か error
		{name: "子が blocked",
			req:    reqView("r1", request.StateWorking, before(time.Hour), kids(liveChild("acme-a", "working"), liveChild("acme-pdf", "blocked"))),
			column: ColumnCheck, action: ActionAnswerChild},
		{name: "子が error（hc）",
			req:    reqView("r1", request.StateWorking, before(time.Hour), kids(liveChild("acme-pdf", "error"))),
			column: ColumnCheck, action: ActionAnswerChild},
		{name: "子が done", req: reqView("r1", request.StateWorking, before(time.Hour), kids(liveChild("acme-a", "done"))), column: ColumnWorking},
		{name: "子が idle（Rex で起動し直された直後）", req: reqView("r1", request.StateWorking, before(time.Hour), kids(liveChild("acme-a", "idle"))), column: ColumnWorking},
		{name: "子が working", req: reqView("r1", request.StateWorking, before(time.Hour), kids(liveChild("acme-a", "working"))), column: ColumnWorking},
		{name: "子の状態が無い", req: reqView("r1", request.StateWorking, before(time.Hour), kids(liveChild("acme-a", ""))), column: ColumnWorking},
		{name: "終わった子の状態が blocked のまま",
			req:    reqView("r1", request.StateWorking, before(time.Hour), kids(hc.Terminal{Address: "t-x", Name: "acme-x", State: "finished", Status: "blocked"})),
			column: ColumnWorking},
		{name: "子を読めない org で、読めた子が blocked",
			req:      reqView("r1", request.StateWorking, before(time.Hour), kids(liveChild("acme-pdf", "blocked"))),
			childErr: true, column: ColumnWorking},
		// 9. 紐づいた項目に、回答が届いていないものがある
		{name: "回答が届かなかった",
			req:    reqView("r1", request.StateWorking, before(time.Hour), linked(answeredUndelivered)),
			column: ColumnCheck, action: ActionRedeliver},
		{name: "回答を、待ち受けが 5 分知らせていない",
			req:    reqView("r1", request.StateWorking, before(time.Hour), linked(item("i1", answered(before(5*time.Minute)), delivery(queue.DeliveryPending, queue.NoticeQueued, before(5*time.Minute), 0)))),
			column: ColumnCheck, action: ActionResumeCommander},
		{name: "回答を、待ち受けがこれから知らせる",
			req:    reqView("r1", request.StateWorking, before(time.Hour), linked(item("i1", answered(before(4*time.Minute)), delivery(queue.DeliveryPending, queue.NoticeQueued, before(4*time.Minute), 0)))),
			column: ColumnWorking},
		{name: "回答の届け先が org と違う",
			req:    reqView("r1", request.StateWorking, before(time.Hour), linked(item("i1", from("lead"), answered(before(time.Minute)), delivery(queue.DeliveryPending, queue.NoticeUnwatched, before(time.Minute), 0)))),
			column: ColumnCheck, action: ActionTellRecipient},
		{name: "回答を 2 回知らせたが、まだ読まれていない（決め 1）",
			req:    reqView("r1", request.StateWorking, before(time.Hour), linked(item("i1", answered(before(20*time.Minute)), delivery(queue.DeliveryAnnounced, queue.NoticeUnread, before(5*time.Minute), 2)))),
			column: ColumnWorking},
		{name: "打ち返しが届かなかった（決め 2）",
			req:    reqView("r1", request.StateWorking, before(time.Hour), linked(item("i1", agentTurn, delivery(queue.DeliveryUndelivered, queue.NoticeUndelivered, before(30*time.Minute), 1)))),
			column: ColumnCheck, action: ActionRedeliver},
		{name: "打ち返しに、AI が返事を書いている",
			req:    reqView("r1", request.StateWorking, before(time.Hour), linked(item("i1", agentTurn, delivery(queue.DeliveryDelivered, "", before(30*time.Minute), 1)))),
			column: ColumnWorking},
		// 10. 上のどれでもない
		{name: "作業中で、気になることが無い",
			req:    reqView("r1", request.StateWorking, before(time.Hour), kids(liveChild("acme-a", "working"))),
			column: ColumnWorking},
		// 2 つの行に当たるときは、先の行の列に入る
		{name: "あなたの番の項目があり、子が blocked（4 が 8 より先）",
			req:    reqView("r1", request.StateWaiting, before(time.Hour), linked(item("i1")), kids(liveChild("acme-pdf", "blocked"))),
			column: ColumnYourTurn},
		{name: "後回しの項目だけで、子が blocked（5 が 8 より先）",
			req:    reqView("r1", request.StateWaiting, before(time.Hour), linked(item("i1", snoozed)), kids(liveChild("acme-pdf", "blocked"))),
			column: ColumnYourTurn, folded: true},
		{name: "あなたの番の項目があり、回答が届いていない項目もある（4 が 9 より先）",
			req:    reqView("r1", request.StateWaiting, before(time.Hour), linked(item("i1"), answeredUndelivered)),
			column: ColumnYourTurn},
		{name: "更新が無く、回答が届いていない（6 が 9 より先）",
			req:    reqView("r1", request.StateWorking, before(3*time.Hour), linked(answeredUndelivered)),
			column: ColumnCheck, action: ActionCheckCommander},
		{name: "未回答の項目が無く、回答が届いていない（7 が 9 より先）",
			req:    reqView("r1", request.StateWaiting, before(time.Hour), linked(answeredUndelivered)),
			column: ColumnCheck, action: ActionReissue},
		{name: "子が blocked で、回答が届いていない（8 が 9 より先）",
			req:    reqView("r1", request.StateWorking, before(time.Hour), linked(answeredUndelivered), kids(liveChild("acme-pdf", "blocked"))),
			column: ColumnCheck, action: ActionAnswerChild},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := KanbanInput{Requests: []RequestView{tt.req}, Now: boardNow}
			if tt.childErr {
				in.ChildErrors = map[string]string{"acme": "hc が無い"}
			}
			k := BuildKanban(in)
			c, ok := cardOf(k, KindRequest, "acme", "r1")
			if tt.column == "" {
				if ok || k.HiddenDone != 1 {
					t.Fatalf("出さずに数えるはず: card = %+v hidden = %d", c, k.HiddenDone)
				}
				return
			}
			if !ok {
				t.Fatalf("カードが無い: %+v", k.Cards)
			}
			if c.Column != tt.column || c.Folded != tt.folded || c.Action != tt.action {
				t.Errorf("column = %s folded = %v action = %q, want %s %v %q（reason: %s）", c.Column, c.Folded, c.Action, tt.column, tt.folded, tt.action, c.Reason)
			}
			if c.Column == ColumnCheck && (c.Reason == "" || ActionLabel(c.Action) == "") {
				t.Errorf("要確認のカードには理由とすることを出す: reason = %q action label = %q", c.Reason, ActionLabel(c.Action))
			}
			if k.HiddenDone != 0 {
				t.Errorf("hidden = %d", k.HiddenDone)
			}
		})
	}
}

// どの依頼にも紐づいていない項目のカードを、design.md の項目の表の順に当てる
func TestKanbanItemColumns(t *testing.T) {
	tests := []struct {
		name   string
		item   queue.Item
		column string // 空なら、カードを出さない
		folded bool
		action string
	}{
		// 1. 開いていて、AI の番（あなたが打ち返したあと）
		{name: "打ち返しに、AI が返事を書いている",
			item: item("i1", agentTurn, delivery(queue.DeliveryDelivered, "", before(30*time.Minute), 1)), column: ColumnWorking},
		{name: "打ち返しを送っている（hc で動く org）",
			item: item("i1", agentTurn, delivery(queue.DeliveryPending, "", before(10*time.Second), 0)), column: ColumnWorking},
		{name: "打ち返しを、待ち受けがこれから知らせる",
			item: item("i1", agentTurn, delivery(queue.DeliveryPending, queue.NoticeQueued, before(4*time.Minute), 0)), column: ColumnWorking},
		{name: "打ち返しを 2 回知らせたが、まだ読まれていない（決め 1）",
			item: item("i1", agentTurn, delivery(queue.DeliveryAnnounced, queue.NoticeUnread, before(5*time.Minute), 2)), column: ColumnWorking},
		{name: "打ち返しが届かなかった（決め 2）",
			item:   item("i1", agentTurn, delivery(queue.DeliveryUndelivered, queue.NoticeUndelivered, before(30*time.Minute), 1)),
			column: ColumnCheck, action: ActionRedeliver},
		{name: "打ち返しの届け先が org と違う",
			item:   item("i1", from("lead"), agentTurn, delivery(queue.DeliveryPending, queue.NoticeUnwatched, before(time.Minute), 0)),
			column: ColumnCheck, action: ActionTellRecipient},
		{name: "打ち返しを、待ち受けが 5 分知らせていない",
			item:   item("i1", agentTurn, delivery(queue.DeliveryPending, queue.NoticeQueued, before(5*time.Minute), 0)),
			column: ColumnCheck, action: ActionResumeCommander},
		// 2. 開いていて、あなたの番
		{name: "あなたの番", item: item("i1"), column: ColumnYourTurn},
		{name: "AI から返事が来て、あなたの番に戻った", item: item("i1", agentReplied), column: ColumnYourTurn},
		{name: "後回しにした", item: item("i1", snoozed), column: ColumnYourTurn, folded: true},
		{name: "後回しの期限が過ぎた", item: item("i1", snoozeEnded), column: ColumnYourTurn},
		// 3. 回答済みで、回答が届いていない
		{name: "回答が届かなかった",
			item:   item("i1", answered(before(time.Hour)), delivery(queue.DeliveryUndelivered, queue.NoticeUndelivered, before(time.Hour), 1)),
			column: ColumnCheck, action: ActionRedeliver},
		{name: "回答の届け先が org と違う",
			item:   item("i1", from("lead"), answered(before(time.Minute)), delivery(queue.DeliveryPending, queue.NoticeUnwatched, before(time.Minute), 0)),
			column: ColumnCheck, action: ActionTellRecipient},
		{name: "回答を、待ち受けが 5 分知らせていない",
			item:   item("i1", answered(before(5*time.Minute)), delivery(queue.DeliveryPending, queue.NoticeQueued, before(5*time.Minute), 0)),
			column: ColumnCheck, action: ActionResumeCommander},
		{name: "回答から 7 日を過ぎても、届いていなければ要確認",
			item:   item("i1", answered(before(10*day)), delivery(queue.DeliveryUndelivered, queue.NoticeUndelivered, before(10*day), 1)),
			column: ColumnCheck, action: ActionRedeliver},
		// 4. 回答済みで、届け先がある
		{name: "回答を届けた",
			item: item("i1", answered(before(time.Hour)), delivery(queue.DeliveryDelivered, "", before(time.Hour), 1)), column: ColumnWorking},
		{name: "回答を送っている（hc で動く org）",
			item: item("i1", answered(before(10*time.Second)), delivery(queue.DeliveryPending, "", before(10*time.Second), 0)), column: ColumnWorking},
		{name: "回答を、待ち受けがこれから知らせる",
			item: item("i1", answered(before(4*time.Minute)), delivery(queue.DeliveryPending, queue.NoticeQueued, before(4*time.Minute), 0)), column: ColumnWorking},
		{name: "回答を 2 回知らせたが、まだ読まれていない（決め 1）",
			item: item("i1", answered(before(20*time.Minute)), delivery(queue.DeliveryAnnounced, queue.NoticeUnread, before(5*time.Minute), 2)), column: ColumnWorking},
		// 5. 回答済みで届け先が無いか、閉じた。7 日以内なら完了（7 日は回答した時刻から数える。決め 3）
		{name: "届け先の無い項目に回答した",
			item: item("i1", from(""), answered(before(day)), delivery(queue.DeliveryNoTarget, "", before(day), 0)), column: ColumnDone},
		{name: "閉じた",
			item: item("i1", answered(before(2*day)), delivery(queue.DeliveryDelivered, "", before(2*day), 1), closedItem), column: ColumnDone},
		{name: "閉じて、回答からちょうど 7 日", item: item("i1", answered(before(7*day)), closedItem), column: ColumnDone},
		{name: "閉じて、回答から 7 日を過ぎた", item: item("i1", answered(before(7*day+time.Second)), closedItem)},
		{name: "届け先が無く、回答から 7 日を過ぎた",
			item: item("i1", from(""), answered(before(8*day)), delivery(queue.DeliveryNoTarget, "", before(8*day), 0))},
		{name: "回答の記録が無いまま閉じた。作ってから 3 日", item: item("i1", created(before(3*day)), closedItem), column: ColumnDone},
		{name: "回答の記録が無いまま閉じた。作ってから 10 日", item: item("i1", created(before(10*day)), closedItem)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			k := BuildKanban(KanbanInput{Items: []queue.Item{tt.item}, Now: boardNow})
			c, ok := cardOf(k, KindItem, "acme", "i1")
			if tt.column == "" {
				if ok || k.HiddenDone != 1 {
					t.Fatalf("出さずに数えるはず: card = %+v hidden = %d", c, k.HiddenDone)
				}
				return
			}
			if !ok {
				t.Fatalf("カードが無い: %+v", k.Cards)
			}
			if c.Column != tt.column || c.Folded != tt.folded || c.Action != tt.action {
				t.Errorf("column = %s folded = %v action = %q, want %s %v %q（reason: %s）", c.Column, c.Folded, c.Action, tt.column, tt.folded, tt.action, c.Reason)
			}
			if c.Column == ColumnCheck && (c.Reason == "" || ActionLabel(c.Action) == "") {
				t.Errorf("要確認のカードには理由とすることを出す: reason = %q action label = %q", c.Reason, ActionLabel(c.Action))
			}
			if c.Title != "項目 i1" || c.Priority != "P2" || c.Type != "decision" {
				t.Errorf("title = %q priority = %q type = %q", c.Title, c.Priority, c.Type)
			}
		})
	}
}

// どの依頼にも紐づいていない、動いている子のカード。子の状態は、hc の working・done・blocked・error・空と、
// Rex の working・done・idle・blocked。working だけが作業中で、ほかは要確認
func TestKanbanChildColumns(t *testing.T) {
	tests := []struct{ status, column string }{
		{"working", ColumnWorking},
		{"done", ColumnCheck},
		{"idle", ColumnCheck},
		{"blocked", ColumnCheck},
		{"error", ColumnCheck},
		{"", ColumnCheck},
	}
	for _, tt := range tests {
		t.Run("状態 "+tt.status, func(t *testing.T) {
			// 紐づかない子の org は、org ごとに読んだときの org から決める（hc のラベルは見ない）
			k := BuildKanban(KanbanInput{Unlinked: []UnlinkedChild{{Org: "kite", Terminal: liveChild("kite-x", tt.status)}}, Now: boardNow})
			c, ok := cardOf(k, KindChild, "kite", "kite-x")
			if !ok {
				t.Fatalf("カードが無い: %+v", k.Cards)
			}
			if c.Column != tt.column {
				t.Errorf("column = %s, want %s", c.Column, tt.column)
			}
			wantAction := ""
			if tt.column == ColumnCheck {
				wantAction = ActionCloseChild
			}
			if c.Action != wantAction || c.Title != "kite-x" || !strings.Contains(c.Reason, "紐づいていない") {
				t.Errorf("action = %q title = %q reason = %q", c.Action, c.Title, c.Reason)
			}
		})
	}
	// 名前の無い子は、見出しを「名前の無い子」にする（hc では名前を付けずに起動できる）
	k := BuildKanban(KanbanInput{Unlinked: []UnlinkedChild{{Org: "kite", Terminal: hc.Terminal{Address: "t9", State: "live", Status: "idle"}}}, Now: boardNow})
	if len(k.Cards) != 1 || k.Cards[0].Title != "名前の無い子" || k.Cards[0].Column != ColumnCheck {
		t.Errorf("名前の無い子: %+v", k.Cards)
	}
	// 終わった子は、カードにしない
	k = BuildKanban(KanbanInput{Unlinked: []UnlinkedChild{{Org: "kite", Terminal: finishedChild("kite-old")}}, Now: boardNow})
	if len(k.Cards) != 0 {
		t.Errorf("終わった子をカードにした: %+v", k.Cards)
	}
}

// 待ち受けが動いていない org のカードは、司令塔がまだ読んでいない届けが 5 分以上残っているときだけ出す（決め 5）
func TestKanbanWaitStopped(t *testing.T) {
	tests := []struct {
		name  string
		items []queue.Item
		reqs  []RequestView
		want  bool
	}{
		{name: "司令塔に届けるものが無い"},
		{name: "回答を、待ち受けが 5 分知らせていない",
			items: []queue.Item{item("i1", answered(before(5*time.Minute)), delivery(queue.DeliveryPending, queue.NoticeQueued, before(5*time.Minute), 0))},
			want:  true},
		{name: "回答したばかり",
			items: []queue.Item{item("i1", answered(before(time.Minute)), delivery(queue.DeliveryPending, queue.NoticeQueued, before(time.Minute), 0))}},
		{name: "知らせた回答を、5 分たっても読んでいない",
			items: []queue.Item{item("i1", answered(before(10*time.Minute)), delivery(queue.DeliveryAnnounced, queue.NoticeUnread, before(6*time.Minute), 1))},
			want:  true},
		{name: "知らせた回答を、司令塔が読んでいる途中",
			items: []queue.Item{item("i1", answered(before(2*time.Minute)), delivery(queue.DeliveryAnnounced, queue.NoticeUnread, before(time.Minute), 1))}},
		{name: "知らせた打ち返しを、5 分たっても読んでいない",
			items: []queue.Item{item("i1", agentTurn, delivery(queue.DeliveryAnnounced, queue.NoticeUnread, before(6*time.Minute), 1))},
			want:  true},
		{name: "閉じた知らせを、待ち受けが 5 分知らせていない",
			reqs: []RequestView{reqView("r1", request.StateDone, before(10*time.Minute), closeNotice(request.DeliveryPending, queue.NoticeQueued, before(10*time.Minute), 0))},
			want: true},
		{name: "届かなかった回答だけ（送り直すのは、あなた）",
			items: []queue.Item{item("i1", answered(before(time.Hour)), delivery(queue.DeliveryUndelivered, queue.NoticeUndelivered, before(time.Hour), 3))}},
		{name: "別の org の回答を、待ち受けが 5 分知らせていない",
			items: []queue.Item{item("i1", inOrg("kite"), answered(before(10*time.Minute)), delivery(queue.DeliveryPending, queue.NoticeQueued, before(10*time.Minute), 0))}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			k := BuildKanban(KanbanInput{Items: tt.items, Requests: tt.reqs, WaitStopped: []string{"acme"}, Now: boardNow})
			c, ok := cardOf(k, KindOrg, "acme", "acme")
			if ok != tt.want {
				t.Fatalf("org のカード = %v, want %v（%+v）", ok, tt.want, k.Cards)
			}
			if ok && (c.Column != ColumnCheck || c.Action != ActionResumeCommander || c.Reason == "") {
				t.Errorf("card = %+v", c)
			}
		})
	}
}

// 紐づいた項目は、依頼のカードの中に出す。紐づけは、閉じた依頼と 7 日を過ぎた依頼も含めて、org の中で見る。
// 閉じた依頼に紐づいた項目のうち、まだ何かが要るものだけ、項目のカードにする（決め 4）
func TestKanbanLinkedItems(t *testing.T) {
	stillOpen := item("i4")
	k := BuildKanban(KanbanInput{
		Requests: []RequestView{
			reqView("r1", request.StateWaiting, before(time.Hour), linked(item("i1"))),
			reqView("r2", request.StateDone, before(day), linked(item("i2", answered(before(day)), closedItem))),
			reqView("r3", request.StateDone, before(10*day), linked(item("i3", answered(before(10*day)), closedItem))),
			reqView("r4", request.StateDone, before(time.Hour), linked(stillOpen)),
		},
		Items: []queue.Item{
			item("i1"),
			item("i2", answered(before(day)), closedItem),
			item("i3", answered(before(10*day)), closedItem),
			stillOpen,
			// 別の org の、同じ id の項目は、acme の依頼に紐づいていない
			item("i1", inOrg("kite")),
		},
		Now: boardNow,
	})
	for _, id := range []string{"i1", "i2", "i3"} {
		if c, ok := cardOf(k, KindItem, "acme", id); ok {
			t.Errorf("紐づいた項目 %s をカードにした: %+v", id, c)
		}
	}
	if c, ok := cardOf(k, KindItem, "acme", "i4"); !ok || c.Column != ColumnYourTurn {
		t.Errorf("閉じた依頼に紐づいた、開いている項目: %+v ok = %v", c, ok)
	}
	// 閉じた依頼のカードには、待っている項目を出さない。その項目は、自分のカードで「あなたの番」に出ている
	if c, ok := cardOf(k, KindRequest, "acme", "r4"); !ok || c.Column != ColumnDone || len(c.Waiting) != 0 || c.Priority != "" {
		t.Errorf("閉じた依頼 r4: %+v ok = %v", c, ok)
	}
	if c, ok := cardOf(k, KindItem, "kite", "i1"); !ok || c.Column != ColumnYourTurn {
		t.Errorf("別の org の項目: %+v ok = %v", c, ok)
	}
	if c, ok := cardOf(k, KindRequest, "acme", "r1"); !ok || c.Column != ColumnYourTurn {
		t.Errorf("r1: %+v ok = %v", c, ok)
	}
	// 7 日を過ぎた依頼だけを数える。その依頼に紐づいた項目は、別に数えない
	if k.HiddenDone != 1 {
		t.Errorf("hidden = %d", k.HiddenDone)
	}
}

// 列の中の並び。あなたの番は、優先度の高い順、同じなら長く待っている順で、後回しは最後。
// ほかの列は新しい順で、要確認では org のカードを先に出す
func TestKanbanOrder(t *testing.T) {
	k := BuildKanban(KanbanInput{
		Requests: []RequestView{
			reqView("rq", request.StateWaiting, before(2*time.Hour), linked(item("ri", priority("P1")))),
			reqView("rd", request.StateDone, before(3*day)),
		},
		Items: []queue.Item{
			item("ri", priority("P1")),
			item("p2old", created(before(5*time.Hour))),
			item("p2new", created(before(time.Hour))),
			item("p0", priority("P0"), created(before(time.Hour))),
			item("snz", priority("P0"), snoozed),
			item("ng1h", answered(before(time.Hour)), delivery(queue.DeliveryUndelivered, queue.NoticeUndelivered, before(time.Hour), 1)),
			item("ng3h", answered(before(3*time.Hour)), delivery(queue.DeliveryUndelivered, queue.NoticeUndelivered, before(3*time.Hour), 1)),
			item("q10m", answered(before(10*time.Minute)), delivery(queue.DeliveryPending, queue.NoticeQueued, before(10*time.Minute), 0)),
			item("w1", answered(before(2*time.Hour)), delivery(queue.DeliveryDelivered, "", before(2*time.Hour), 1)),
			item("w2", answered(before(time.Hour)), delivery(queue.DeliveryDelivered, "", before(time.Hour), 1)),
			item("d1", answered(before(day)), closedItem),
		},
		WaitStopped: []string{"acme"},
		Now:         boardNow,
	})
	var got []string
	for _, c := range k.Cards {
		got = append(got, c.Column+":"+c.ID)
	}
	want := []string{
		"your-turn:p0", "your-turn:rq", "your-turn:p2old", "your-turn:p2new", "your-turn:snz",
		"check:acme", "check:q10m", "check:ng1h", "check:ng3h",
		"working:w2", "working:w1",
		"done:d1", "done:rd",
	}
	if !slices.Equal(got, want) {
		t.Errorf("並び:\n got  %v\n want %v", got, want)
	}
}

// 依頼のカードには、あなたを待っている項目と、子の 4 つ（名前・動いているか・状態・状態が変わった時刻）を出す
func TestKanbanRequestCardContents(t *testing.T) {
	changed := before(10 * time.Minute)
	v := reqView("r1", request.StateWaiting, before(time.Hour),
		linked(item("i1", priority("P1")), item("i2", snoozed), item("i3", answered(before(time.Hour)), delivery(queue.DeliveryDelivered, "", before(time.Hour), 1))),
		kids(hc.Terminal{Address: "t1", Name: "acme-migrate", State: "live", Status: "working", StatusMS: changed.UnixMilli(), Title: "移行", Cwd: "/x"},
			finishedChild("acme-old")))
	k := BuildKanban(KanbanInput{Requests: []RequestView{v}, Now: boardNow})
	c, ok := cardOf(k, KindRequest, "acme", "r1")
	if !ok {
		t.Fatalf("カードが無い: %+v", k.Cards)
	}
	if c.Title != "依頼 r1" || c.Priority != "P1" || c.Request == nil || c.Request.ID != "r1" || !c.At.Equal(before(time.Hour)) {
		t.Errorf("card = %+v", c)
	}
	if len(c.Waiting) != 2 || c.Waiting[0] != (WaitingItem{ID: "i1", Priority: "P1", Type: "decision", Title: "項目 i1"}) ||
		c.Waiting[1] != (WaitingItem{ID: "i2", Priority: "P2", Type: "decision", Title: "項目 i2", Snoozed: true}) {
		t.Errorf("waiting = %+v", c.Waiting)
	}
	if len(c.Children) != 2 {
		t.Fatalf("children = %+v", c.Children)
	}
	if ch := c.Children[0]; ch.Name != "acme-migrate" || !ch.Live || ch.Status != "working" || !ch.StatusAt.Equal(changed) {
		t.Errorf("children[0] = %+v", ch)
	}
	if ch := c.Children[1]; ch.Name != "acme-old" || ch.Live || ch.Status != "" || !ch.StatusAt.IsZero() {
		t.Errorf("children[1] = %+v", ch)
	}
}

// カードの理由の 1 行には、止まっている子の名前と状態、届いていない件数、知らせた回数を入れる。取り下げた依頼には印を付ける
func TestKanbanReasons(t *testing.T) {
	ng := func(id string) queue.Item {
		return item(id, answered(before(time.Hour)), delivery(queue.DeliveryUndelivered, queue.NoticeUndelivered, before(time.Hour), 1))
	}
	k := BuildKanban(KanbanInput{
		Requests: []RequestView{
			reqView("blocked", request.StateWorking, before(time.Hour), kids(liveChild("acme-pdf", "blocked"))),
			reqView("ng", request.StateWorking, before(time.Hour), linked(ng("i1"), ng("i2"))),
			reqView("unread", request.StateWorking, before(time.Hour), linked(item("i3", answered(before(20*time.Minute)), delivery(queue.DeliveryAnnounced, queue.NoticeUnread, before(5*time.Minute), 2)))),
			reqView("dropped", request.StateDropped, before(day)),
			// 未配達の項目を最後に置く。最初に見つけた項目の すること を出す誤りでも、落ちるようにするため
			reqView("mixed", request.StateWorking, before(time.Hour), linked(
				item("i8", from("lead"), answered(before(time.Minute)), delivery(queue.DeliveryPending, queue.NoticeUnwatched, before(time.Minute), 0)),
				item("i9", answered(before(10*time.Minute)), delivery(queue.DeliveryPending, queue.NoticeQueued, before(10*time.Minute), 0)),
				ng("i7"))),
			reqView("unwatched", request.StateWorking, before(time.Hour), linked(
				item("i4", from("lead"), answered(before(time.Minute)), delivery(queue.DeliveryPending, queue.NoticeUnwatched, before(time.Minute), 0)),
				item("i5", from("lead"), answered(before(time.Minute)), delivery(queue.DeliveryPending, queue.NoticeUnwatched, before(time.Minute), 0)),
				item("i6", from("acme-commander"), answered(before(time.Minute)), delivery(queue.DeliveryPending, queue.NoticeUnwatched, before(time.Minute), 0)))),
		},
		Now: boardNow,
	})
	reason := func(id string) string {
		c, _ := cardOf(k, KindRequest, "acme", id)
		return c.Reason
	}
	if r := reason("blocked"); !strings.Contains(r, "acme-pdf") || !strings.Contains(r, "blocked") {
		t.Errorf("blocked: %q", r)
	}
	if r := reason("ng"); !strings.Contains(r, "2 件") {
		t.Errorf("ng: %q", r)
	}
	if r := reason("unread"); !strings.Contains(r, "2 回") {
		t.Errorf("unread: %q", r)
	}
	// すること は届け先のタブを開くことなので、届け先の名前を 1 回ずつ出す
	if r := reason("unwatched"); !strings.Contains(r, "（lead・acme-commander）") || !strings.Contains(r, "3 件") {
		t.Errorf("unwatched: %q", r)
	}
	// 届けが止まった項目が 3 件あっても、出している すること（送り直す）で片付くのは 1 件
	if c, _ := cardOf(k, KindRequest, "acme", "mixed"); c.Action != ActionRedeliver || !strings.Contains(c.Reason, "（1 件）") {
		t.Errorf("mixed: action = %q, reason = %q", c.Action, c.Reason)
	}
	if c, _ := cardOf(k, KindRequest, "acme", "dropped"); !c.Dropped {
		t.Errorf("dropped: %+v", c)
	}
}

// Rex で動く org の待ち受けは、届け先が org と違う項目を知らせない。届け先は司令塔とは限らないので、
// カードは届け先の名前を出し、届け先のタブを開くよう案内する
func TestKanbanUnwatchedPointsToRecipient(t *testing.T) {
	k := BuildKanban(KanbanInput{
		Items: []queue.Item{item("i1", from("lead"), answered(before(time.Minute)), delivery(queue.DeliveryPending, queue.NoticeUnwatched, before(time.Minute), 0))},
		Now:   boardNow,
	})
	c, ok := cardOf(k, KindItem, "acme", "i1")
	if !ok {
		t.Fatalf("項目のカードが無い: %+v", k.Cards)
	}
	// すること は、回答の届けにも打ち返しの届けにも出るので、どちらかの名前を書かない
	if c.Action != ActionTellRecipient || !strings.Contains(c.Reason, "lead") || !strings.Contains(c.ActionLabel, "届け先") ||
		strings.Contains(c.ActionLabel, "司令塔") || strings.Contains(c.ActionLabel, "回答") {
		t.Errorf("action = %q, reason = %q, action label = %q", c.Action, c.Reason, c.ActionLabel)
	}
}

// LoadKanban は、依頼の記録がある org ごとに依頼と子を読み、キューの項目と、待ち受けが動いていない org を足して、列を決める。
// 項目の Turn と Notice は、本物の記録から Store.read が作ったものを使う。
// 子は、Rex で動く org（acme）は Rex から、ほかの org（inari111）は hc から読む
func TestLoadKanbanReadsEachOrg(t *testing.T) {
	s, f, _ := newSource(t) // acme（キューと依頼の記録）、inari111（依頼の記録だけ）、blog（キューだけ）
	now := at("12:00")
	s.Now = func() time.Time { return now }
	s.Queues.Now = s.Now
	markRex(t, s, "acme")
	requests := func(org string, at time.Time) *request.Store {
		t.Helper()
		st, err := s.Requests(org)
		if err != nil {
			t.Fatal(err)
		}
		st.Now = func() time.Time { return at }
		return st
	}
	store := func(org string) *queue.Store {
		t.Helper()
		st, err := s.Queues.Store(org)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	acme := store("acme")
	add := func(st *queue.Store, at time.Time, typ, pri, from, title string) queue.Item {
		t.Helper()
		st.Now = func() time.Time { return at }
		in := queue.AddInput{Type: typ, Priority: pri, Area: "blog", From: from, Title: title}
		if typ == "decision" {
			in.Options = []queue.Option{{Key: "A", Label: "a"}, {Key: "B", Label: "b"}}
		}
		it, err := st.Add(in)
		if err != nil {
			t.Fatal(err)
		}
		return it
	}

	// acme: あなたの番の項目を紐づけた依頼
	mine := add(acme, now.Add(-time.Hour), "decision", "P1", "acme", "v1 をいつ止めるか")
	rA, err := requests("acme", now.Add(-time.Hour)).Add(request.AddInput{Title: "記事 API の移行"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := requests("acme", now.Add(-time.Hour)).LinkItem(rA.ID, mine.ID); err != nil {
		t.Fatal(err)
	}
	// acme: 子が blocked の依頼。Rex で動く org の子は、依頼の記録の子の一覧（hcq req child）で紐づける。
	// acme-old は、もう終わった子（Rex にタブが無い）
	rB, err := requests("acme", now.Add(-30*time.Minute)).Add(request.AddInput{Title: "請求書 PDF の文字化け"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{{"acme-old", "block:old"}, {"acme-pdf", "block:pdf"}} {
		if _, err := requests("acme", now.Add(-30*time.Minute)).LinkChild(rB.ID, c[0], c[1]); err != nil {
			t.Fatal(err)
		}
	}
	// acme: 3 時間更新が無いが、子が動いている依頼。子を読めないときに、動いている子が無いとみて要確認（依頼の 6）にしない
	rC, err := requests("acme", now.Add(-3*time.Hour)).Add(request.AddInput{Title: "検索の索引の作り直し"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := requests("acme", now.Add(-3*time.Hour)).LinkChild(rC.ID, "acme-index", "block:idx"); err != nil {
		t.Fatal(err)
	}
	// acme: 10 分前に回答したが、待ち受けがまだ知らせていない項目（Rex で動く org なので pending のまま）
	ans := add(acme, now.Add(-20*time.Minute), "decision", "P2", "acme", "ログの形式")
	acme.Now = func() time.Time { return now.Add(-10 * time.Minute) }
	if _, err := acme.Answer(ans.ID, queue.Answer{Action: "choose", Choice: "A", Via: "web"}); err != nil {
		t.Fatal(err)
	}
	// acme: 10 日前に閉じた依頼
	old, err := requests("acme", now.Add(-12*24*time.Hour)).Add(request.AddInput{Title: "古い依頼"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := requests("acme", now.Add(-10*24*time.Hour)).Set(old.ID, request.SetInput{State: request.StateDone}); err != nil {
		t.Fatal(err)
	}
	// inari111: ユーザー待ちなのに、未回答の項目が無い依頼
	rI, err := requests("inari111", now.Add(-time.Hour)).Add(request.AddInput{Title: "hcq の改善"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := requests("inari111", now.Add(-time.Hour)).Set(rI.ID, request.SetInput{State: request.StateWaiting}); err != nil {
		t.Fatal(err)
	}
	// blog: キューだけの org の項目
	b1 := add(store("blog"), now.Add(-2*time.Hour), "fyi", "P3", "blog", "夜間バッチが 2 回続けて失敗した")
	f.Terminals = []hc.Terminal{
		// hc get に失敗した子は、hc ls の結果のまま（ラベルが空）で紐づかない子に入る。org は、読んだ org から決める
		{Address: "t2", Name: "inari111-forgot", State: "live", Status: "done", Labels: map[string]string{"org": "inari111"}},
	}
	f.GetErr = map[string]error{"t2": errors.New("hc get に失敗")}
	// acme の Rex のセッション。司令塔は、紐づかない子に出ない。acme-forgot は、どの依頼にも紐づいていない子
	pdfAt := now.Add(-5 * time.Minute)
	rf := &rex.Fake{Sessions: []rex.FakeSession{{Name: "acme", Tabs: []rex.FakeTab{
		rex.ClaudeTab("acme-commander", "block:c", "idle", now),
		rex.ClaudeTab("acme-pdf", "block:pdf", "blocked", pdfAt),
		rex.ClaudeTab("acme-index", "block:idx", "working", now.Add(-time.Minute)),
		rex.ClaudeTab("acme-forgot", "block:f", "idle", now.Add(-time.Hour)),
	}}}}
	s.Rex = &rex.Reader{Client: rf}

	got := func(k Kanban) []string {
		var out []string
		for _, c := range k.Cards {
			out = append(out, c.Column+" "+c.Kind+" "+c.Org+"/"+c.ID)
		}
		slices.Sort(out)
		return out
	}
	k, err := s.LoadKanban(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"check child acme/acme-forgot",
		"check child inari111/inari111-forgot",
		"check item acme/" + ans.ID,
		"check org acme/acme",
		"check request acme/" + rB.ID,
		"check request inari111/" + rI.ID,
		"working request acme/" + rC.ID,
		"your-turn item blog/" + b1.ID,
		"your-turn request acme/" + rA.ID,
	}
	if g := got(k); !slices.Equal(g, want) || k.HiddenDone != 1 || len(k.ChildErrors) != 0 {
		t.Fatalf("all:\n got  %v hidden = %d errors = %v\n want %v", g, k.HiddenDone, k.ChildErrors, want)
	}
	if c, _ := cardOf(k, KindItem, "acme", ans.ID); c.Action != ActionResumeCommander {
		t.Errorf("知らせる前のまま 10 分の回答: %+v", c)
	}
	// Rex の子も、ボードが読む 4 つ（名前・動いているか・状態・状態が変わった時刻）が埋まる。
	// 終わった子は、状態と時刻が空（Rex には、終わった Claude Code の記録が残らない）で、止まった子に数えない
	wantKids := []Child{{Name: "acme-old"}, {Name: "acme-pdf", Live: true, Status: "blocked", StatusAt: pdfAt}}
	if c, _ := cardOf(k, KindRequest, "acme", rB.ID); c.Action != ActionAnswerChild || c.Reason != "子が止まっている（acme-pdf が blocked）" ||
		!slices.EqualFunc(c.Children, wantKids, func(a, b Child) bool {
			return a.Name == b.Name && a.Live == b.Live && a.Status == b.Status && a.StatusAt.Equal(b.StatusAt)
		}) {
		t.Errorf("子が blocked の依頼: %+v", c)
	}
	if c, _ := cardOf(k, KindChild, "acme", "acme-forgot"); c.Action != ActionCloseChild || len(c.Children) != 1 || c.Children[0].Status != "idle" {
		t.Errorf("Rex で動く org の紐づかない子: %+v", c)
	}

	// Rex で動く org だけを出すときは、hc を呼ばない
	f.Calls = nil
	if _, err := s.LoadKanban(t.Context(), "acme"); err != nil || len(f.Calls) != 0 {
		t.Errorf("acme: err = %v, hc の呼び出し = %v", err, f.Calls)
	}

	// org で絞る。キューだけの org と、依頼の記録だけの org も読める
	for org, want := range map[string][]string{
		"blog":     {"your-turn item blog/" + b1.ID},
		"inari111": {"check child inari111/inari111-forgot", "check request inari111/" + rI.ID},
	} {
		k, err := s.LoadKanban(t.Context(), org)
		if err != nil {
			t.Fatalf("%s: %v", org, err)
		}
		if g := got(k); !slices.Equal(g, want) {
			t.Errorf("%s:\n got  %v\n want %v", org, g, want)
		}
	}

	// 子を読めないときは、読めなかった org を返し、その org では子で決まる列（6 と 8）を当てない。
	// hc で動く org と Rex で動く org は別々に読むので、片方が読めなくても、もう片方の org は子で列を決める
	f.Err = errors.New("hc が無い")
	k, err = s.LoadKanban(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	if k.ChildErrors["inari111"] != "hc が無い" || len(k.ChildErrors) != 1 {
		t.Errorf("hc が無い: errors = %v", k.ChildErrors)
	}
	if _, ok := cardOf(k, KindChild, "inari111", "inari111-forgot"); ok {
		t.Errorf("hc が無い: 子を読めないのに、紐づかない子のカードを出した")
	}
	if c, _ := cardOf(k, KindRequest, "acme", rB.ID); c.Column != ColumnCheck {
		t.Errorf("hc が無い: Rex で動く org の、子が blocked の依頼: %+v", c)
	}
	f.Err, rf.Err = nil, errors.New("rex が無い")
	k, err = s.LoadKanban(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	if k.ChildErrors["acme"] != "rex が無い" || len(k.ChildErrors) != 1 {
		t.Errorf("rex が無い: errors = %v", k.ChildErrors)
	}
	if c, _ := cardOf(k, KindRequest, "acme", rB.ID); c.Column != ColumnWorking {
		t.Errorf("rex が無い: 子を読めないときの、子が blocked の依頼: %+v", c)
	}
	if c, _ := cardOf(k, KindRequest, "acme", rC.ID); c.Column != ColumnWorking {
		t.Errorf("rex が無い: 子を読めないときの、3 時間更新の無い依頼: %+v", c)
	}
	if _, ok := cardOf(k, KindChild, "acme", "acme-forgot"); ok {
		t.Errorf("rex が無い: 子を読めないのに、紐づかない子のカードを出した")
	}
	if _, ok := cardOf(k, KindChild, "inari111", "inari111-forgot"); !ok {
		t.Errorf("rex が無い: hc で動く org の紐づかない子が消えた")
	}
	f.Err = errors.New("hc が無い")
	if k, err = s.LoadKanban(t.Context(), ""); err != nil || len(k.ChildErrors) != 2 {
		t.Errorf("両方とも無い: err = %v errors = %v", err, k.ChildErrors)
	}

	// キューも依頼の記録も無い org
	if _, err := s.LoadKanban(t.Context(), "nope"); !errors.Is(err, queue.ErrNoQueue) {
		t.Errorf("無い org: err = %v", err)
	}
}
