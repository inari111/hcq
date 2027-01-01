package overview

import (
	"slices"
	"testing"
	"time"

	"github.com/inari111/hcq/internal/hc"
	"github.com/inari111/hcq/internal/queue"
	"github.com/inari111/hcq/internal/request"
	"github.com/inari111/hcq/internal/rex"
)

// columnIDs は、列のカードを「種類/id」で、並べた順に返す。畳んだものは除く
func columnIDs(k Kanban, col string) []string {
	var out []string
	for _, c := range k.Cards {
		if c.Column == col && !c.Folded {
			out = append(out, c.Kind+"/"+c.ID)
		}
	}
	return out
}

// 依頼にまとめると、列の件数と、キューの未回答の件数が食い違う。どれに答えればよいかも、開くまで分からない
func TestKanbanOneCardPerWaitingItem(t *testing.T) {
	a, b, c := item("a"), item("b", priority("P1")), item("c")
	late := item("late", snoozed)
	k := BuildKanban(KanbanInput{
		Requests: []RequestView{reqView("r1", request.StateWaiting, before(time.Hour), linked(a, b, late))},
		Items:    []queue.Item{a, b, c, late},
		Now:      boardNow,
	})
	if got, want := columnIDs(k, ColumnYourTurn), []string{"item/b", "item/a", "item/c"}; !slices.Equal(got, want) {
		t.Errorf("あなたの番 = %v, want %v", got, want)
	}
	if c, ok := cardOf(k, KindItem, "acme", "late"); !ok || !c.Folded {
		t.Errorf("後回しの項目: %+v ok = %v", c, ok)
	}
	if c, ok := cardOf(k, KindRequest, "acme", "r1"); ok {
		t.Errorf("項目のカードで分かる依頼を、二重に出した: %+v", c)
	}
	if k.HiddenDone != 0 {
		t.Errorf("出さない依頼を、終わったものに数えた: %d", k.HiddenDone)
	}
}

// 1 件答えたら、そのカードだけが移る。最後の 1 件でも、依頼のカードが要確認に現れない
func TestKanbanAnswerRemovesOnlyThatCard(t *testing.T) {
	sent := func(it queue.Item) queue.Item {
		answered(before(time.Second))(&it)
		delivery(queue.DeliveryPending, queue.NoticeQueued, before(time.Second), 0)(&it)
		return it
	}
	board := func(items ...queue.Item) Kanban {
		return BuildKanban(KanbanInput{
			Requests: []RequestView{reqView("r1", request.StateWaiting, before(time.Hour), linked(items...))}, Items: items, Now: boardNow})
	}
	a, b := item("a"), item("b")
	for _, tt := range []struct {
		name           string
		k              Kanban
		yours, working []string
	}{
		{"答える前", board(a, b), []string{"item/a", "item/b"}, nil},
		{"1 件答えた", board(sent(a), b), []string{"item/b"}, []string{"item/a"}},
		{"最後の 1 件も答えた", board(sent(a), sent(b)), nil, []string{"item/a", "item/b"}},
	} {
		if got := columnIDs(tt.k, ColumnYourTurn); !slices.Equal(got, tt.yours) {
			t.Errorf("%s: あなたの番 = %v, want %v", tt.name, got, tt.yours)
		}
		if got := columnIDs(tt.k, ColumnWorking); !slices.Equal(got, tt.working) {
			t.Errorf("%s: 作業中 = %v, want %v", tt.name, got, tt.working)
		}
		if got := columnIDs(tt.k, ColumnCheck); len(got) != 0 {
			t.Errorf("%s: 要確認 = %v", tt.name, got)
		}
	}
}

// 同じ依頼に答えを待つ項目がほかにあっても、届いていない回答は要確認に出す。隠れると、送り直せないまま作業が止まる
func TestKanbanLinkedUndeliveredStaysVisible(t *testing.T) {
	ng := item("ng", answered(before(time.Hour)), delivery(queue.DeliveryUndelivered, queue.NoticeUndelivered, before(time.Hour), 1))
	slow := item("slow", agentTurn, delivery(queue.DeliveryPending, queue.NoticeQueued, before(10*time.Minute), 0))
	open := item("open")
	k := BuildKanban(KanbanInput{
		Requests: []RequestView{reqView("r1", request.StateWaiting, before(time.Hour), linked(open, ng, slow))},
		Items:    []queue.Item{open, ng, slow}, Now: boardNow})
	if c, ok := cardOf(k, KindItem, "acme", "ng"); !ok || c.Column != ColumnCheck || c.Action != ActionRedeliver || c.Reason == "" {
		t.Errorf("届いていない回答: %+v ok = %v", c, ok)
	}
	if c, ok := cardOf(k, KindItem, "acme", "slow"); !ok || c.Column != ColumnCheck || c.Action != ActionResumeCommander {
		t.Errorf("知らせていない打ち返し: %+v ok = %v", c, ok)
	}
	if got := columnIDs(k, ColumnYourTurn); !slices.Equal(got, []string{"item/open"}) {
		t.Errorf("あなたの番 = %v", got)
	}
}

func TestKanbanItemCardHasRequestTitle(t *testing.T) {
	a, free, other := item("a", func(it *queue.Item) { it.Summary = "1 行目\n2 行目\x1b[31m" }), item("free"), item("a", inOrg("kite"))
	// 閉じた依頼と、終わっていない依頼の両方に紐づく項目では、今進めている依頼の名前を出す
	k := BuildKanban(KanbanInput{
		Requests: []RequestView{
			reqView("old", request.StateDone, before(time.Hour), linked(a)),
			reqView("r1", request.StateWaiting, before(time.Hour), linked(a)),
		},
		Items: []queue.Item{a, free, other}, Now: boardNow})
	if c, _ := cardOf(k, KindItem, "acme", "a"); c.RequestID != "r1" || c.RequestTitle != "依頼 r1" || c.Summary != "1 行目\n2 行目[31m" {
		t.Errorf("a: %+v", c)
	}
	for _, c := range []struct{ org, id string }{{"acme", "free"}, {"kite", "a"}} {
		if got, ok := cardOf(k, KindItem, c.org, c.id); !ok || got.RequestID != "" || got.RequestTitle != "" {
			t.Errorf("依頼に紐づいていない %s/%s: %+v ok = %v", c.org, c.id, got, ok)
		}
	}
}

func TestKanbanItemCardShowsWhatChanged(t *testing.T) {
	reply := func(text string, changed ...string) func(*queue.Item) {
		return func(it *queue.Item) {
			agentReplied(it)
			it.Thread[1].Text, it.Thread[1].Changed = text, changed
		}
	}
	items := []queue.Item{
		item("fixed", reply("直した", "summary", "options")),
		item("said", reply("差分は\x07これ。\n2 行目")),
		item("none"),
		item("asked", agentTurn, delivery(queue.DeliveryDelivered, "", before(30*time.Minute), 1)),
	}
	k := BuildKanban(KanbanInput{Items: items, Now: boardNow})
	for id, want := range map[string]string{"fixed": "要約・選択肢を直した", "said": "返事: 差分はこれ。", "none": "", "asked": ""} {
		if c, ok := cardOf(k, KindItem, "acme", id); !ok || c.Update != want {
			t.Errorf("%s: update = %q, want %q", id, c.Update, want)
		}
	}
}

// 止まった子は、開いて答えるまで進まないので先に出す。記録に無いことは、推測で埋めない
func TestBoardCrewShowsActivityAndStopReason(t *testing.T) {
	rexChild := func(name, status, msg, kind string) hc.Terminal {
		c := liveChild(name, status)
		c.Title, c.StopKind, c.Rex = msg, kind, rex.NewPlace("acme", name, c.Address)
		return c
	}
	ask := rexChild("acme-ask", "blocked", "どちらに\x1bしますか", "question")
	hcChild := liveChild("acme-hc", "working")
	hcChild.Title = "端末の題"
	k := BuildKanban(KanbanInput{
		Requests: []RequestView{
			reqView("r1", request.StateWaiting, before(time.Hour), linked(item("i1")),
				kids(rexChild("acme-run", "working", "テストを\n実行している", ""), ask, finishedChild("acme-old"))),
			// 同じ子が 2 つの依頼に紐づいていても、1 人に数える
			reqView("r2", request.StateWorking, before(time.Hour), kids(ask)),
		},
		Unlinked: []UnlinkedChild{
			{Org: "acme", Terminal: rexChild("acme-idle", "idle", "前の作業の文", "")},
			{Org: "acme", Terminal: rexChild("acme-perm", "blocked", "", "something-new")},
			{Org: "acme", Terminal: hcChild},
		},
		Now: boardNow,
	})
	want := []CrewMember{
		{Org: "acme", Name: "acme-ask", Status: "blocked", Activity: "どちらにしますか", StopReason: "質問への答えを待っている", RequestID: "r1", RequestTitle: "依頼 r1"},
		{Org: "acme", Name: "acme-perm", Status: "blocked", StopReason: "something-new"},
		{Org: "acme", Name: "acme-hc", Status: "working"},
		{Org: "acme", Name: "acme-run", Status: "working", Activity: "テストを 実行している", RequestID: "r1", RequestTitle: "依頼 r1"},
		{Org: "acme", Name: "acme-idle", Status: "idle"},
	}
	if !slices.Equal(k.Crew, want) {
		t.Errorf("crew:\n got  %+v\n want %+v", k.Crew, want)
	}
	// あなたの番の項目がある依頼でも、子が止まっていれば要確認に出す。項目に答えても、止まった子は進まないため
	if c, ok := cardOf(k, KindRequest, "acme", "r1"); !ok || c.Column != ColumnCheck || c.Action != ActionAnswerChild {
		t.Errorf("r1: %+v ok = %v", c, ok)
	}
}

// 閉じた依頼の項目に答えたあと、回答が司令塔に渡るまでは、カードが消えずに作業中へ移る。渡ったら、依頼のカードが代わりになる
func TestKanbanClosedRequestKeepsAnswerOnItsWay(t *testing.T) {
	onWay := item("way", answered(before(time.Minute)), delivery(queue.DeliveryPending, queue.NoticeQueued, before(time.Minute), 0))
	done := item("done", answered(before(time.Minute)), delivery(queue.DeliveryDelivered, "", before(time.Minute), 1))
	k := BuildKanban(KanbanInput{
		Requests: []RequestView{reqView("r1", request.StateDone, before(time.Hour), linked(onWay, done))},
		Items:    []queue.Item{onWay, done}, Now: boardNow})
	if got := columnIDs(k, ColumnWorking); !slices.Equal(got, []string{"item/way"}) {
		t.Errorf("作業中 = %v", got)
	}
	if got := columnIDs(k, ColumnDone); !slices.Equal(got, []string{"request/r1"}) {
		t.Errorf("完了 = %v", got)
	}
}
