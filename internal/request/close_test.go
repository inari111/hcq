package request

import (
	"context"
	"errors"
	"testing"
	"time"
)

// fakeSender は送った先と文を記録する。err を入れると送れなかったことにする
type fakeSender struct {
	err  error
	sent []string
}

func (f *fakeSender) Send(_ context.Context, to, msg string) error {
	f.sent = append(f.sent, to+": "+msg)
	return f.err
}

func TestCloseNotifiesCommander(t *testing.T) {
	s, now := newStore(t)
	r, _ := s.Add(AddInput{Title: "記事 API の移行"})
	*now = t0.Add(time.Hour)
	f := &fakeSender{}
	got, err := s.Close(context.Background(), f, r.ID, "tui")
	if err != nil {
		t.Fatal(err)
	}
	if got.State != StateDone || got.Delivery == nil || got.Delivery.State != DeliveryDelivered ||
		got.Delivery.To != "acme" || got.Delivery.Attempts != 1 || got.Undelivered() {
		t.Fatalf("close = %+v delivery = %+v", got, got.Delivery)
	}
	if len(got.Notes) != 1 || got.Notes[0].Text != "ユーザーが閉じた（tui）" || !got.UpdatedAt.Equal(*now) {
		t.Fatalf("notes = %+v", got.Notes)
	}
	want := "acme: hcq 依頼 20261115-1850-01（記事 API の移行）をユーザーが閉じた。handoff.md の該当する進行中を片付ける"
	if len(f.sent) != 1 || f.sent[0] != want {
		t.Fatalf("sent = %q", f.sent)
	}
	// 終わった依頼は閉じられない。送り直しても、届いていれば送らない
	if _, err := s.Close(context.Background(), f, r.ID, "web"); !errors.Is(err, ErrAlreadyClosed) {
		t.Fatalf("2 回目の close: err = %v", err)
	}
	if _, err := s.Redeliver(context.Background(), f, r.ID); err != nil || len(f.sent) != 1 {
		t.Fatalf("届いた依頼の送り直し: err = %v sent = %d", err, len(f.sent))
	}
}

func TestCloseUndeliveredThenRedeliver(t *testing.T) {
	s, _ := newStore(t)
	r, _ := s.Add(AddInput{Title: "記事 API の移行"})
	other, _ := s.Add(AddInput{Title: "ログイン不具合の調査"})
	f := &fakeSender{err: errors.New("hc send が exit 3 で終わった: not_found")}
	got, err := s.Close(context.Background(), f, r.ID, "web")
	if err != nil {
		t.Fatalf("送れなくてもエラーにしない: %v", err)
	}
	if got.State != StateDone || !got.Undelivered() || got.Delivery.Error != "hc send が exit 3 で終わった: not_found" {
		t.Fatalf("close = %+v delivery = %+v", got, got.Delivery)
	}
	if again, _ := s.Get(r.ID); !again.Undelivered() {
		t.Fatal("未配達の印を書き戻していない")
	}
	if left, err := s.RedeliverAll(context.Background(), f); err != nil || left != 1 {
		t.Fatalf("left = %d err = %v", left, err)
	}
	f.err = nil
	if left, err := s.RedeliverAll(context.Background(), f); err != nil || left != 0 {
		t.Fatalf("left = %d err = %v", left, err)
	}
	got, _ = s.Get(r.ID)
	if got.Delivery.State != DeliveryDelivered || got.Delivery.Attempts != 3 || got.Delivery.Error != "" {
		t.Fatalf("delivery = %+v", got.Delivery)
	}
	// 閉じていない依頼は送り直しの対象ではない
	if _, err := s.Redeliver(context.Background(), f, other.ID); !errors.Is(err, ErrNotClosed) {
		t.Fatalf("err = %v", err)
	}
	if len(f.sent) != 3 {
		t.Fatalf("sent = %q", f.sent)
	}
}

func TestCloseNotFound(t *testing.T) {
	s, _ := newStore(t)
	if _, err := s.Close(context.Background(), &fakeSender{}, "20261115-0000-01", "tui"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

// 閉じた知らせを送っている途中でプロセスが終わり、pending のまま残った依頼は、未配達として送り直す。
// 残したままだと既定の一覧から消え、id を知らなければ送り直せない
func TestRedeliverAbandonedClose(t *testing.T) {
	s, now := newStore(t)
	r, _ := s.Add(AddInput{Title: "記事 API の移行"})
	if _, err := s.update(r.ID, func(r *Request) error {
		r.State = StateDone
		r.Delivery = &Delivery{To: "acme", State: DeliveryPending, At: *now}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(r.ID); got.Undelivered() {
		t.Fatal("送っている最中の依頼を未配達にした")
	}

	*now = t0.Add(time.Hour)
	if got, _ := s.Get(r.ID); !got.Undelivered() {
		t.Fatalf("delivery = %+v", got.Delivery)
	}
	f := &fakeSender{}
	if left, err := s.RedeliverAll(context.Background(), f); err != nil || left != 0 || len(f.sent) != 1 {
		t.Fatalf("left = %d err = %v sent = %q", left, err, f.sent)
	}
}
