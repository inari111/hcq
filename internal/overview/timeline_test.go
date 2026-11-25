package overview

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/inari111/hcq/internal/hc"
	"github.com/inari111/hcq/internal/queue"
	"github.com/inari111/hcq/internal/request"
)

func at(hm string) time.Time {
	t, err := time.Parse("2006-01-02 15:04", "2026-11-17 "+hm)
	if err != nil {
		panic(err)
	}
	return t
}

// line はテストで比べるための 1 行（時刻 種類 誰 中身 [題]）
func line(e Event) string {
	s := e.At.UTC().Format("15:04") + " " + e.Kind
	if e.Who != "" {
		s += " " + e.Who
	}
	s += " " + e.Text
	if e.Ref != "" {
		s += " [" + e.Ref + "]"
	}
	return s
}

func TestTimelineOrdersNewestFirst(t *testing.T) {
	r := request.Request{
		Title: "記事 API の\n移行", CreatedAt: at("11:55"),
		Notes: []request.Note{
			{At: at("12:03"), Text: "再現できた。\n次はテスト"},
			{At: at("13:00"), Text: "ユーザーが閉じた（tui）"},
		},
		Delivery: &request.Delivery{To: "acme", State: request.DeliveryUndelivered, Error: "not_found", At: at("13:00")},
	}
	items := []queue.Item{{
		ID: "it-1", Title: "published_at を移すか", Priority: "P1", Type: "decision", From: "acme-migrate", CreatedAt: at("12:10"),
		Options: []queue.Option{{Key: "A", Label: "そのまま"}, {Key: "B", Label: "移す"}},
		Thread: []queue.ThreadEntry{
			{Role: queue.RoleUser, Text: "差分を見せて", At: at("12:20")},
			{Role: queue.RoleAgent, Text: "貼った", At: at("12:30")},
		},
		Answer:   &queue.Answer{Action: "choose", Choice: "A", Comment: "急がない", At: at("12:41")},
		Delivery: &queue.Delivery{State: queue.DeliveryUndelivered},
	}}
	children := []hc.Terminal{
		{Address: "t1", Name: "acme-migrate", State: "live", Status: "working", StatusMS: at("12:42").UnixMilli()},
		{Address: "t2", Name: "acme-old", State: "finished", Status: "done", StatusMS: at("12:50").UnixMilli()}, // 終わった子は出さない
		{Address: "t3", Name: "acme-new", State: "live"},                                                        // status_ms が無い子は出さない
	}

	got := Timeline(r, items, children)
	var lines []string
	for _, e := range got {
		lines = append(lines, line(e))
	}
	want := []string{
		// 同じ時刻のものは、後に起きた（後に足した）ほうが上
		"13:00 notified acme 閉じたことを司令塔に知らせられなかった: not_found",
		"13:00 note ユーザーが閉じた（tui）",
		"12:42 child acme-migrate working",
		"12:41 answer あなた choose A（そのまま） · 届いていない — 急がない [published_at を移すか]",
		"12:30 reply acme-migrate 貼った [published_at を移すか]",
		"12:20 comment あなた 差分を見せて [published_at を移すか]",
		"12:10 item acme-migrate P1 decision を出した [published_at を移すか]",
		"12:03 note 再現できた。 次はテスト",
		"11:55 created 依頼を作った: 記事 API の 移行",
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("timeline =\n%s\nwant\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	if !got[0].Warn || !got[3].Warn || got[1].Warn {
		t.Fatalf("warn = %+v", got)
	}
}

func TestTimelineOnlyCreated(t *testing.T) {
	got := Timeline(request.Request{Title: "x", CreatedAt: at("09:00")}, nil, nil)
	if len(got) != 1 || got[0].Kind != EventCreated {
		t.Fatalf("timeline = %+v", got)
	}
}

// LoadRequests は、紐づいた項目のやり取りと、生きている子の status_ms（hc get）からタイムラインを作る
func TestLoadRequestsBuildsTimeline(t *testing.T) {
	s, f, _ := newSource(t)
	r := mustAdd(t, s, "acme", "記事 API の移行")
	q, _ := s.Queues.Store("acme")
	it, _ := q.Add(queue.AddInput{Type: "review", Priority: "P2", Area: "blog", Title: "計画を見てほしい"})
	if _, err := q.Reply(it.ID, "差分を見せて", "tui"); err != nil {
		t.Fatal(err)
	}
	st, _ := s.Requests("acme")
	if _, err := st.LinkItem(r.ID, it.ID); err != nil {
		t.Fatal(err)
	}
	changed := time.Now().Add(time.Minute).Truncate(time.Millisecond)
	f.Terminals = []hc.Terminal{{Address: "t1", Name: "acme-migrate", State: "live", Status: "blocked", StatusMS: changed.UnixMilli(),
		Labels: map[string]string{"org": "acme", request.LabelKey: r.ID}}}

	b, err := s.LoadRequests(context.Background(), "acme", false)
	if err != nil || len(b.Requests) != 1 {
		t.Fatalf("board = %+v err = %v", b, err)
	}
	tl := b.Requests[0].Timeline
	if len(tl) != 4 {
		t.Fatalf("timeline = %+v", tl)
	}
	if tl[0].Kind != EventChild || tl[0].Who != "acme-migrate" || tl[0].Text != "blocked" || !tl[0].At.Equal(changed) {
		t.Fatalf("子の状態が先頭に無い: %+v", tl[0])
	}
	if tl[1].Kind != EventComment || tl[2].Kind != EventItem || tl[3].Kind != EventCreated {
		t.Fatalf("timeline = %+v", tl)
	}
}
