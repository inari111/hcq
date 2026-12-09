package request

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/inari111/hcq/internal/queue"
)

// newRexStore は、Rex で動く org（acme）の依頼の Store を返す
func newRexStore(t *testing.T) (*Store, *time.Time) {
	t.Helper()
	s, now := newStore(t)
	s.Rex = true
	return s, now
}

// closed は、ユーザーが閉じた依頼を 1 つ作る
func closed(t *testing.T, s *Store, f *fakeSender) Request {
	t.Helper()
	r, err := s.Add(AddInput{Title: "記事 API の移行"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Close(context.Background(), f, r.ID, "tui")
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// Rex で動く org では、閉じたことを hc send で送らない。pending のまま残し、司令塔の側の待ち受けが拾う
func TestCloseInRexOrgLeavesPending(t *testing.T) {
	s, now := newRexStore(t)
	f := &fakeSender{}
	got := closed(t, s, f)
	if got.State != StateDone || got.Delivery == nil || got.Delivery.State != DeliveryPending || got.Delivery.To != "acme" || got.Delivery.Attempts != 0 {
		t.Fatalf("close = %+v delivery = %+v", got, got.Delivery)
	}
	if len(f.sent) != 0 {
		t.Fatalf("hc send を呼んだ: %q", f.sent)
	}
	// 司令塔が長いターンの途中なら、知らせられないまま何十分も続く。undelivered に直さない
	*now = t0.Add(time.Hour)
	if again, _ := s.Get(got.ID); again.Delivery.State != DeliveryPending || again.Undelivered() {
		t.Fatalf("1 時間後: delivery = %+v", again.Delivery)
	}
}

func TestAnnounceRequestFollowsPolicy(t *testing.T) {
	s, now := newRexStore(t)
	r := closed(t, s, &fakeSender{})
	p := queue.AnnouncePolicy{Every: 5 * time.Minute, Max: 3}
	steps := []struct {
		after        time.Duration
		wantStep     queue.Step
		wantState    string
		wantAttempts int
	}{
		{0, queue.StepAnnounce, DeliveryAnnounced, 1},
		{time.Minute, queue.StepWait, DeliveryAnnounced, 1},
		{5 * time.Minute, queue.StepAnnounce, DeliveryAnnounced, 2},
		{10 * time.Minute, queue.StepAnnounce, DeliveryAnnounced, 3},
		{14 * time.Minute, queue.StepWait, DeliveryAnnounced, 3},
		{15 * time.Minute, queue.StepGiveUp, DeliveryUndelivered, 3},
	}
	for _, st := range steps {
		*now = t0.Add(st.after)
		got, step, err := s.Announce(r.ID, "acme", p)
		if err != nil || step != st.wantStep || got.Delivery.State != st.wantState || got.Delivery.Attempts != st.wantAttempts || got.Delivery.To != "acme" {
			t.Fatalf("%v 後: step = %v delivery = %+v err = %v", st.after, step, got.Delivery, err)
		}
		if saved, _ := s.Get(r.ID); saved.Delivery.State != st.wantState || saved.Delivery.Attempts != st.wantAttempts {
			t.Fatalf("%v 後: 記録 = %+v", st.after, saved.Delivery)
		}
	}
	if got, _ := s.Get(r.ID); !got.Undelivered() || got.Delivery.Error != queue.UnreadError || got.Notice(true) != queue.NoticeUndelivered {
		t.Fatalf("最後: delivery = %+v", got.Delivery)
	}
}

func TestAnnounceRequestSkips(t *testing.T) {
	s, _ := newRexStore(t)
	p := queue.DefaultAnnouncePolicy()
	r := closed(t, s, &fakeSender{})
	for _, to := range []string{"", "acme-lead"} {
		if got, step, err := s.Announce(r.ID, to, p); err != nil || step != queue.StepWait || got.Delivery.State != DeliveryPending {
			t.Fatalf("宛先 %q: step = %v delivery = %+v err = %v", to, step, got.Delivery, err)
		}
	}
	open, _ := s.Add(AddInput{Title: "閉じていない依頼"})
	if _, step, err := s.Announce(open.ID, "acme", p); err != nil || step != queue.StepWait {
		t.Fatalf("閉じていない依頼: step = %v err = %v", step, err)
	}
}

// hcq req ack は、知らせの前（pending）でも、知らせたあと（announced）でも、あきらめたあと（undelivered）でも delivered にする
func TestAck(t *testing.T) {
	s, now := newRexStore(t)
	p := queue.AnnouncePolicy{Every: time.Minute, Max: 1}

	pending := closed(t, s, &fakeSender{})
	if got, err := s.Ack(pending.ID); err != nil || got.Delivery.State != DeliveryDelivered || got.Notice(true) != "" {
		t.Fatalf("pending から: delivery = %+v err = %v", got.Delivery, err)
	}
	if _, step, _ := s.Announce(pending.ID, "acme", p); step != queue.StepWait {
		t.Fatalf("読まれた依頼を知らせた: step = %v", step)
	}

	announced := closed(t, s, &fakeSender{})
	s.Announce(announced.ID, "acme", p)
	if got, _ := s.Get(announced.ID); got.Notice(true) != queue.NoticeUnread {
		t.Fatalf("知らせたあとの区分 = %q", got.Notice(true))
	}
	if got, err := s.Ack(announced.ID); err != nil || got.Delivery.State != DeliveryDelivered || got.Delivery.Attempts != 1 {
		t.Fatalf("announced から: delivery = %+v err = %v", got.Delivery, err)
	}

	gaveUp := closed(t, s, &fakeSender{})
	s.Announce(gaveUp.ID, "acme", p)
	*now = t0.Add(time.Minute)
	if _, step, _ := s.Announce(gaveUp.ID, "acme", p); step != queue.StepGiveUp {
		t.Fatalf("step = %v", step)
	}
	if got, err := s.Ack(gaveUp.ID); err != nil || got.Delivery.State != DeliveryDelivered || got.Delivery.Error != "" {
		t.Fatalf("undelivered から: delivery = %+v err = %v", got.Delivery, err)
	}
	// 2 回実行しても、エラーにしない
	if got, err := s.Ack(gaveUp.ID); err != nil || got.Delivery.State != DeliveryDelivered {
		t.Fatalf("2 回目: delivery = %+v err = %v", got.Delivery, err)
	}

	open, _ := s.Add(AddInput{Title: "閉じていない依頼"})
	if _, err := s.Ack(open.ID); !errors.Is(err, ErrNotClosed) {
		t.Fatalf("閉じていない依頼: err = %v", err)
	}
	if _, err := s.Ack("20261115-0000-01"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("無い依頼: err = %v", err)
	}
}

// Rex で動く org の送り直しは、hc send を呼ばずに pending に戻す。あとは待ち受けが拾う
func TestRedeliverInRexOrgRequeues(t *testing.T) {
	s, now := newRexStore(t)
	f := &fakeSender{}
	p := queue.AnnouncePolicy{Every: time.Minute, Max: 1}
	r := closed(t, s, f)
	other := closed(t, s, f)
	s.Announce(r.ID, "acme", p)
	// announced の依頼は戻さない。放っておけば、待ち受けが知らせ直す
	if got, err := s.Redeliver(context.Background(), f, r.ID); err != nil || got.Delivery.State != DeliveryAnnounced {
		t.Fatalf("announced の送り直し: delivery = %+v err = %v", got.Delivery, err)
	}
	*now = t0.Add(time.Minute)
	s.Announce(r.ID, "acme", p)
	s.Announce(other.ID, "acme", p)
	*now = t0.Add(2 * time.Minute)
	s.Announce(other.ID, "acme", p)

	got, err := s.Redeliver(context.Background(), f, r.ID)
	if err != nil || got.Delivery.State != DeliveryPending || got.Delivery.Attempts != 0 || got.Delivery.Error != "" || got.Delivery.To != "acme" {
		t.Fatalf("delivery = %+v err = %v", got.Delivery, err)
	}
	left, err := s.RedeliverAll(context.Background(), f)
	if err != nil || left != 1 {
		t.Fatalf("left = %d err = %v", left, err)
	}
	if got, _ := s.Get(other.ID); got.Delivery.State != DeliveryPending {
		t.Fatalf("other = %+v", got.Delivery)
	}
	if len(f.sent) != 0 {
		t.Fatalf("hc send を呼んだ: %q", f.sent)
	}
}

// 印を外した org（Rex から hc に戻した org）では、announced のまま残った依頼を、hc send で送り直せる
func TestAnnouncedRequestRedeliversWithoutMarker(t *testing.T) {
	s, _ := newRexStore(t)
	f := &fakeSender{}
	r := closed(t, s, f)
	s.Announce(r.ID, "acme", queue.DefaultAnnouncePolicy())
	s.Rex = false
	if got, _ := s.Get(r.ID); !got.Undelivered() || got.Delivery.Error != queue.UnreadError {
		t.Fatalf("印を外したあと: delivery = %+v", got.Delivery)
	}
	if left, err := s.RedeliverAll(context.Background(), f); err != nil || left != 0 || len(f.sent) != 1 {
		t.Fatalf("left = %d err = %v sent = %q", left, err, f.sent)
	}
	if got, _ := s.Get(r.ID); got.Delivery.State != DeliveryDelivered {
		t.Fatalf("送り直したあと: delivery = %+v", got.Delivery)
	}
}

// 待ち受けが出す文には、読んだ印の付け方を書く。司令塔が skill を読み直していなくても、知らせ直しを止められる
func TestWaitMessage(t *testing.T) {
	r := Request{ID: "20261115-1850-01", Org: "acme", Title: "記事 API の移行"}
	msg := WaitMessage(r)
	for _, want := range []string{CloseMessage(r), "hcq req ack 20261115-1850-01 --org acme"} {
		if !strings.Contains(msg, want) {
			t.Errorf("%q が無い: %s", want, msg)
		}
	}
	if strings.Contains(msg, "\n") {
		t.Errorf("1 行になっていない: %q", msg)
	}
}

// 届けが進んでいないと分かった依頼は、閉じたあとも既定の一覧に残す
func TestStuck(t *testing.T) {
	tests := []struct {
		state    string
		attempts int
		age      time.Duration
		want     bool
	}{
		{DeliveryPending, 0, 0, false},
		{DeliveryPending, 0, queue.StuckAfter, true}, // 待ち受けが動いていないまま 5 分たった
		{DeliveryAnnounced, 1, time.Hour, false},
		{DeliveryAnnounced, 2, 0, true},
		{DeliveryUndelivered, 3, 0, true},
		{DeliveryUndelivered, 1, 0, true}, // hc send で送れなかった依頼
		{DeliveryDelivered, 1, time.Hour, false},
	}
	for _, tt := range tests {
		r := Request{State: StateDone, Delivery: &Delivery{State: tt.state, Attempts: tt.attempts, At: t0.Add(-tt.age)}}
		if got := r.Stuck(t0); got != tt.want {
			t.Errorf("%s（知らせ %d 回、%v 前）: Stuck = %v", tt.state, tt.attempts, tt.age, got)
		}
	}
	if (Request{State: StateDone}).Stuck(t0) {
		t.Error("司令塔が自分で終えた依頼（届けの記録が無い）を、届いていない依頼にした")
	}
}

// 画面に出す区分。hc で動く org の pending は、hc send を実行しているあいだだけなので出さない
func TestNotice(t *testing.T) {
	pending := Request{State: StateDone, Delivery: &Delivery{State: DeliveryPending}}
	if got := pending.Notice(true); got != queue.NoticeQueued {
		t.Errorf("Rex で動く org の pending = %q", got)
	}
	if got := pending.Notice(false); got != "" {
		t.Errorf("hc で動く org の pending = %q", got)
	}
	undelivered := Request{State: StateDone, Delivery: &Delivery{State: DeliveryUndelivered}}
	if got := undelivered.Notice(false); got != queue.NoticeUndelivered {
		t.Errorf("hc で動く org の undelivered = %q", got)
	}
}
