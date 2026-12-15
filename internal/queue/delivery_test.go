package queue

import (
	"testing"
	"time"
)

var announceT0 = time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)

func TestAnnouncePolicyNext(t *testing.T) {
	p := AnnouncePolicy{Every: 5 * time.Minute, Max: 3}
	tests := []struct {
		name     string
		state    string
		attempts int
		elapsed  time.Duration // 最後に状態を書いてからの時間
		want     Step
	}{
		{"pending はすぐ知らせる", DeliveryPending, 0, 0, StepAnnounce},
		{"pending は時間がたっていても知らせる", DeliveryPending, 0, time.Hour, StepAnnounce},
		{"1 回知らせて 5 分たつ前は待つ", DeliveryAnnounced, 1, 5*time.Minute - time.Second, StepWait},
		{"1 回知らせて 5 分たったら知らせ直す", DeliveryAnnounced, 1, 5 * time.Minute, StepAnnounce},
		{"2 回知らせて 5 分たったら知らせ直す", DeliveryAnnounced, 2, 6 * time.Minute, StepAnnounce},
		{"3 回知らせて 5 分たつ前は待つ", DeliveryAnnounced, 3, 4 * time.Minute, StepWait},
		{"3 回知らせて 5 分たったらあきらめる", DeliveryAnnounced, 3, 5 * time.Minute, StepGiveUp},
		{"読まれたものは何もしない", DeliveryDelivered, 1, time.Hour, StepWait},
		{"届かなかったものは送り直されるまで何もしない", DeliveryUndelivered, 3, time.Hour, StepWait},
		{"届け先の無いものは何もしない", DeliveryNoTarget, 0, time.Hour, StepWait},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := Delivery{State: tt.state, Attempts: tt.attempts, At: announceT0}
			if got := p.Next(d, announceT0.Add(tt.elapsed)); got != tt.want {
				t.Fatalf("Next = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestDeliveryAnnounceCountsAndStamps(t *testing.T) {
	now := announceT0.Add(time.Minute)
	got := Delivery{State: DeliveryPending, At: announceT0}.Announce(now)
	if got.State != DeliveryAnnounced || got.Attempts != 1 || !got.At.Equal(now) || got.Error != "" {
		t.Fatalf("1 回目 = %+v", got)
	}
	got = got.Announce(now.Add(5 * time.Minute))
	if got.State != DeliveryAnnounced || got.Attempts != 2 || !got.At.Equal(now.Add(5*time.Minute)) {
		t.Fatalf("2 回目 = %+v", got)
	}
}

func TestDeliveryGiveUpBecomesUndelivered(t *testing.T) {
	now := announceT0.Add(15 * time.Minute)
	got := Delivery{State: DeliveryAnnounced, Attempts: 3, At: announceT0}.GiveUp(now)
	if got.State != DeliveryUndelivered || got.Attempts != 3 || got.Error != UnreadError || !got.At.Equal(now) {
		t.Fatalf("got = %+v", got)
	}
}

// 司令塔が読んだら、知らせの前（pending）でも、知らせたあと（announced）でも、あきらめたあと（undelivered）でも delivered にする
func TestDeliveryReadFrom(t *testing.T) {
	now := announceT0.Add(time.Minute)
	for _, state := range []string{DeliveryPending, DeliveryAnnounced, DeliveryUndelivered} {
		got, ok := Delivery{State: state, Attempts: 2, At: announceT0, Error: "x"}.Read(now)
		if !ok || got.State != DeliveryDelivered || got.Attempts != 2 || got.Error != "" || !got.At.Equal(now) {
			t.Errorf("%s から: got = %+v ok = %v", state, got, ok)
		}
	}
	for _, state := range []string{DeliveryDelivered, DeliveryNoTarget} {
		d := Delivery{State: state, At: announceT0}
		if got, ok := d.Read(now); ok || got != d {
			t.Errorf("%s から: got = %+v ok = %v（変えないはず）", state, got, ok)
		}
	}
}

// 待ち受けに戻せるのは、届かなかったもの（undelivered）だけ。戻したら、知らせた回数を数え直す
func TestDeliveryRequeue(t *testing.T) {
	now := announceT0.Add(time.Hour)
	got, ok := Delivery{State: DeliveryUndelivered, Attempts: 3, At: announceT0, Error: UnreadError}.Requeue(now)
	if !ok || got.State != DeliveryPending || got.Attempts != 0 || got.Error != "" || !got.At.Equal(now) {
		t.Fatalf("got = %+v ok = %v", got, ok)
	}
	for _, state := range []string{DeliveryPending, DeliveryAnnounced, DeliveryDelivered, DeliveryNoTarget} {
		d := Delivery{State: state, Attempts: 1, At: announceT0}
		if got, ok := d.Requeue(now); ok || got != d {
			t.Errorf("%s から: got = %+v ok = %v（変えないはず）", state, got, ok)
		}
	}
}

// 記録を読むときの直し方。hc で動く org と Rex で動く org で違う
func TestSettleDelivery(t *testing.T) {
	old := announceT0.Add(-time.Hour)
	tests := []struct {
		name      string
		rex       bool
		state     string
		at        time.Time
		wantState string
		wantError string
	}{
		{"hc: 送っている最中の pending はそのまま", false, DeliveryPending, announceT0, DeliveryPending, ""},
		{"hc: 60 秒を過ぎた pending は、送信が途中で止まったものとして undelivered", false, DeliveryPending, old, DeliveryUndelivered, AbandonedError},
		{"hc: announced は、送り直せるように undelivered", false, DeliveryAnnounced, announceT0, DeliveryUndelivered, UnreadError},
		{"hc: delivered はそのまま", false, DeliveryDelivered, old, DeliveryDelivered, ""},
		{"Rex: pending は何分続いてもそのまま（司令塔のターンが終わるまで知らせられない）", true, DeliveryPending, old, DeliveryPending, ""},
		{"Rex: announced はそのまま", true, DeliveryAnnounced, old, DeliveryAnnounced, ""},
		{"Rex: undelivered はそのまま", true, DeliveryUndelivered, old, DeliveryUndelivered, "前の理由"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := Delivery{State: tt.state, At: tt.at, Attempts: 1}
			if tt.state == DeliveryUndelivered {
				d.Error = "前の理由"
			}
			got := d.Settle(tt.rex, announceT0)
			if got.State != tt.wantState || got.Error != tt.wantError || got.Attempts != 1 || !got.At.Equal(tt.at) {
				t.Fatalf("got = %+v", got)
			}
		})
	}
}

func TestItemAnnounceable(t *testing.T) {
	answered := Item{Org: "acme", From: "acme", Status: StatusAnswered, Answer: &Answer{Action: "ack"}, Delivery: &Delivery{State: DeliveryPending}}
	commented := Item{Org: "acme", From: "acme", Status: StatusOpen, Turn: TurnAgent, Delivery: &Delivery{State: DeliveryPending}}
	child := answered
	child.From = "acme-agent-docs"
	tests := []struct {
		name string
		it   Item
		to   string
		rex  bool
		want bool
	}{
		{"回答が付いた項目", answered, "acme", true, true},
		{"コメントが返された項目（AI の番）", commented, "acme", true, true},
		{"届け先が違う", answered, "acme-lead", true, false},
		{"待つ側の名前が空", answered, "", true, false},
		{"届けの記録が無い", Item{Org: "acme", From: "acme", Status: StatusOpen, Turn: TurnUser}, "acme", true, false},
		{"司令塔が処理を終えた（closed）", func() Item { it := answered; it.Status = StatusClosed; return it }(), "acme", true, false},
		{"Rex: 子が from の項目も、org の司令塔に知らせる", child, "acme", true, true},
		{"Rex: org の名前は大文字小文字を無視する", child, "ACME", true, true},
		{"Rex: 子が from の項目は、その子の名前でも受け取れる", child, "acme-agent-docs", true, true},
		{"Rex: org でも from でもない名前には知らせない", child, "acme-lead", true, false},
		{"hc: 子が from の項目は、org の名前では受け取らない（hc send が子に届ける）", child, "acme", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.it.Announceable(tt.to, tt.rex); got != tt.want {
				t.Fatalf("Announceable = %v, want %v", got, tt.want)
			}
		})
	}
}

// 画面に出す区分。ターミナルの画面と Web UI が、同じ決まりで印を出す
func TestDeliveryNotice(t *testing.T) {
	item := func(state, from, status string) Item {
		return Item{Org: "acme", From: from, Status: status, Delivery: &Delivery{State: state}}
	}
	tests := []struct {
		name string
		rex  bool
		it   Item
		want string
	}{
		{"届かなかった", false, item(DeliveryUndelivered, "acme", StatusAnswered), NoticeUndelivered},
		{"Rex: 届かなかった", true, item(DeliveryUndelivered, "acme", StatusAnswered), NoticeUndelivered},
		{"Rex: 知らせたが読まれていない", true, item(DeliveryAnnounced, "acme", StatusAnswered), NoticeUnread},
		{"Rex: 届け先が org と違う pending も、待ち受けが司令塔に知らせる前", true, item(DeliveryPending, "acme-lead", StatusAnswered), NoticeQueued},
		{"Rex: 届け先が org と同じ pending は、待ち受けが知らせる前", true, item(DeliveryPending, "acme", StatusAnswered), NoticeQueued},
		{"hc: 届け先が org と違っても、hc send が届けるので印を出さない", false, item(DeliveryPending, "acme-lead", StatusAnswered), ""},
		{"hc: pending は hc send を実行しているあいだだけなので、印を出さない", false, item(DeliveryPending, "acme", StatusAnswered), ""},
		{"Rex: 読まれた", true, item(DeliveryDelivered, "acme", StatusAnswered), ""},
		{"Rex: 届け先が空（no-target）", true, item(DeliveryNoTarget, "", StatusAnswered), ""},
		{"Rex: 閉じた項目は、知らせたままでも印を出さない", true, item(DeliveryAnnounced, "acme", StatusClosed), ""},
		{"届けの記録が無い", true, Item{Org: "acme", From: "acme", Status: StatusOpen}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.it.DeliveryNotice(tt.rex); got != tt.want {
				t.Fatalf("DeliveryNotice = %q, want %q", got, tt.want)
			}
		})
	}
}

// 届けが進んでいないと分かったものだけを、画面の既定の一覧に残す
func TestStuck(t *testing.T) {
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	item := func(state string, attempts int, age time.Duration, from, status string) Item {
		return Item{Org: "acme", From: from, Status: status, Delivery: &Delivery{State: state, Attempts: attempts, At: now.Add(-age)}}
	}
	tests := []struct {
		name string
		it   Item
		want bool
	}{
		{"届かなかった", item(DeliveryUndelivered, 3, 0, "acme", StatusAnswered), true},
		{"知らせ直しても読まれていない", item(DeliveryAnnounced, 2, 0, "acme", StatusAnswered), true},
		{"1 回知らせただけ（司令塔が読むまでの数秒）", item(DeliveryAnnounced, 1, time.Hour, "acme", StatusAnswered), false},
		{"回答した直後（待ち受けがすぐ知らせる）", item(DeliveryPending, 0, StuckAfter-time.Second, "acme", StatusAnswered), false},
		{"知らせる前のまま 5 分（待ち受けが動いていない）", item(DeliveryPending, 0, StuckAfter, "acme", StatusAnswered), true},
		{"届け先が org と違う回答の直後（待ち受けが司令塔にすぐ知らせる）", item(DeliveryPending, 0, 0, "acme-lead", StatusAnswered), false},
		{"読まれた", item(DeliveryDelivered, 1, time.Hour, "acme", StatusAnswered), false},
		{"閉じた項目は、司令塔が処理を終えている", item(DeliveryUndelivered, 3, 0, "acme", StatusClosed), false},
		{"届けの記録が無い", Item{Org: "acme", From: "acme", Status: StatusAnswered}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.it.Stuck(now); got != tt.want {
				t.Fatalf("Stuck = %v, want %v", got, tt.want)
			}
		})
	}
}
