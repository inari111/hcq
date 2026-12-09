package deliver

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/inari111/hcq/internal/queue"
)

// setupRex は、setup の org（acme）に Rex で動く印を置く。項目の届け先（from）は org と同じ名前にする
func setupRex(t *testing.T) (*Service, *fakeSender, queue.Item) {
	t.Helper()
	svc, fs, _ := setup(t)
	if err := os.WriteFile(filepath.Join(svc.Queues.Root, "acme", "rex"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := svc.Queues.Store("acme")
	if err != nil {
		t.Fatal(err)
	}
	it, err := st.Add(queue.AddInput{
		Type: "decision", Priority: "P1", Area: "rex", From: "acme", Title: "t",
		Options: []queue.Option{{Key: "A", Label: "案 A"}, {Key: "B", Label: "案 B"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return svc, fs, it
}

// Rex で動く org では、回答を hc send で送らない。pending のまま残し、司令塔の側の待ち受け（hcq wait）が拾う
func TestAnswerInRexOrgLeavesPending(t *testing.T) {
	svc, fs, it := setupRex(t)
	got, err := svc.Answer(context.Background(), "acme", it.ID, queue.Answer{Action: "choose", Choice: "B"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != queue.StatusAnswered || got.Delivery.State != queue.DeliveryPending || got.Delivery.Attempts != 0 {
		t.Fatalf("got = %+v delivery = %+v", got, got.Delivery)
	}
	if len(fs.sent) != 0 {
		t.Fatalf("hc send を呼んだ: %q", fs.sent)
	}
}

func TestReplyInRexOrgLeavesPending(t *testing.T) {
	svc, fs, it := setupRex(t)
	got, err := svc.Reply(context.Background(), "acme", it.ID, "案 C は無いか", "tui")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != queue.StatusOpen || got.Turn != queue.TurnAgent || got.Delivery.State != queue.DeliveryPending {
		t.Fatalf("got = %+v delivery = %+v", got, got.Delivery)
	}
	if len(fs.sent) != 0 {
		t.Fatalf("hc send を呼んだ: %q", fs.sent)
	}
}

// Rex で動く org の送り直しは、届かなかった項目を pending に戻すだけ。あとは待ち受けが拾う
func TestRedeliverInRexOrgRequeues(t *testing.T) {
	svc, fs, it := setupRex(t)
	ctx := context.Background()
	if _, err := svc.Answer(ctx, "acme", it.ID, queue.Answer{Action: "choose", Choice: "A"}); err != nil {
		t.Fatal(err)
	}
	// pending と announced は、送り直しの対象ではない。放っておけば、待ち受けが知らせる
	if _, err := svc.Redeliver(ctx, "acme", it.ID); err == nil {
		t.Fatal("pending の項目を送り直せた")
	}
	st, _ := svc.Queues.Store("acme")
	p := queue.AnnouncePolicy{Every: time.Nanosecond, Max: 1}
	st.Announce(it.ID, "acme", p)
	if _, err := svc.Redeliver(ctx, "acme", it.ID); err == nil {
		t.Fatal("announced の項目を送り直せた")
	}
	time.Sleep(time.Millisecond)
	if _, step, _ := st.Announce(it.ID, "acme", p); step != queue.StepGiveUp {
		t.Fatalf("step = %v", step)
	}

	got, err := svc.Redeliver(ctx, "acme", it.ID)
	if err != nil || got.Delivery.State != queue.DeliveryPending || got.Delivery.Attempts != 0 {
		t.Fatalf("delivery = %+v err = %v", got.Delivery, err)
	}

	st.Announce(it.ID, "acme", p)
	time.Sleep(time.Millisecond)
	st.Announce(it.ID, "acme", p)
	left, err := svc.RedeliverAll(ctx, "acme")
	if err != nil || left != 1 {
		t.Fatalf("left = %d err = %v", left, err)
	}
	if got, _, _ := st.Get(it.ID); got.Delivery.State != queue.DeliveryPending {
		t.Fatalf("delivery = %+v", got.Delivery)
	}
	if len(fs.sent) != 0 {
		t.Fatalf("hc send を呼んだ: %q", fs.sent)
	}
}

// Rex で動く org を hc に戻す（印を外す）と、announced や pending のまま残った回答を、hc send で送り直せる
func TestRedeliverAfterMarkerRemoved(t *testing.T) {
	svc, fs, it := setupRex(t)
	ctx := context.Background()
	if _, err := svc.Answer(ctx, "acme", it.ID, queue.Answer{Action: "choose", Choice: "A"}); err != nil {
		t.Fatal(err)
	}
	st, _ := svc.Queues.Store("acme")
	if _, step, err := st.Announce(it.ID, "acme", queue.DefaultAnnouncePolicy()); err != nil || step != queue.StepAnnounce {
		t.Fatalf("step = %v err = %v", step, err)
	}
	if err := os.Rename(filepath.Join(svc.Queues.Root, "acme", "rex"), filepath.Join(svc.Queues.Root, "rex.parked")); err != nil {
		t.Fatal(err)
	}
	left, err := svc.RedeliverAll(ctx, "acme")
	if err != nil || left != 0 || len(fs.sent) != 1 {
		t.Fatalf("left = %d err = %v sent = %q", left, err, fs.sent)
	}
	st, _ = svc.Queues.Store("acme")
	if got, _, _ := st.Get(it.ID); got.Delivery.State != queue.DeliveryDelivered {
		t.Fatalf("delivery = %+v", got.Delivery)
	}
}

// 印の無い org は、今までどおり hc send で届ける
func TestAnswerWithoutMarkerStillSends(t *testing.T) {
	svc, fs, it := setup(t)
	got, err := svc.Answer(context.Background(), "acme", it.ID, queue.Answer{Action: "choose", Choice: "A"})
	if err != nil || got.Delivery.State != queue.DeliveryDelivered || len(fs.sent) != 1 {
		t.Fatalf("delivery = %+v err = %v sent = %q", got.Delivery, err, fs.sent)
	}
}
