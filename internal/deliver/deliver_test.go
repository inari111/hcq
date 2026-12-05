package deliver

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/inari111/hcq/internal/queue"
)

type fakeSender struct {
	err  error
	sent []string
}

func (f *fakeSender) Send(_ context.Context, to, msg string) error {
	f.sent = append(f.sent, to+": "+msg)
	return f.err
}

func setup(t *testing.T) (*Service, *fakeSender, queue.Item) {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "acme", "queue"), 0o700); err != nil {
		t.Fatal(err)
	}
	reg := &queue.Registry{Root: root}
	st, err := reg.Store("acme")
	if err != nil {
		t.Fatal(err)
	}
	it, err := st.Add(queue.AddInput{
		Type: "decision", Priority: "P1", Area: "v2", From: "acme-lead-v2", Title: "t",
		Options: []queue.Option{{Key: "A", Label: "案 A"}, {Key: "B", Label: "案 B"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	fs := &fakeSender{}
	return &Service{Queues: reg, Sender: fs}, fs, it
}

func TestAnswerDelivers(t *testing.T) {
	svc, fs, it := setup(t)
	got, err := svc.Answer(context.Background(), "acme", it.ID, queue.Answer{Action: "choose", Choice: "B", Comment: "理由は\n2 行"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Delivery.State != queue.DeliveryDelivered {
		t.Fatalf("delivery = %+v", got.Delivery)
	}
	if len(fs.sent) != 1 {
		t.Fatalf("sent = %v", fs.sent)
	}
	msg := fs.sent[0]
	for _, want := range []string{"acme-lead-v2: ", "B（案 B）", "理由は 2 行", "hcq get " + it.ID + " --org acme", "hcq close " + it.ID + " --org acme"} {
		if !strings.Contains(msg, want) {
			t.Errorf("%q が無い: %s", want, msg)
		}
	}
	if strings.Contains(msg, "\n") {
		t.Errorf("改行が残っている: %q", msg)
	}
}

func TestAnswerKeepsUndeliveredAndRedelivers(t *testing.T) {
	svc, fs, it := setup(t)
	fs.err = errors.New("exit 9 blocked")
	got, err := svc.Answer(context.Background(), "acme", it.ID, queue.Answer{Action: "choose", Choice: "A"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Delivery.State != queue.DeliveryUndelivered || got.Status != queue.StatusAnswered {
		t.Fatalf("got %+v", got)
	}
	left, err := svc.RedeliverAll(context.Background(), "acme")
	if err != nil || left != 1 {
		t.Fatalf("left=%d err=%v", left, err)
	}
	fs.err = nil
	left, err = svc.RedeliverAll(context.Background(), "acme")
	if err != nil || left != 0 {
		t.Fatalf("left=%d err=%v", left, err)
	}
	st, _ := svc.Queues.Store("acme")
	got, _, _ = st.Get(it.ID)
	if got.Delivery.State != queue.DeliveryDelivered || got.Delivery.Attempts != 3 {
		t.Fatalf("delivery = %+v", got.Delivery)
	}
	if _, err := svc.Redeliver(context.Background(), "acme", it.ID); err == nil {
		t.Fatal("届いた項目を送り直せた")
	}
}

func TestMessageTruncatesLongComment(t *testing.T) {
	it := queue.Item{ID: "x", Answer: &queue.Answer{Action: "reject", Comment: strings.Repeat("あ", 500)}}
	msg := Message(it, "")
	if strings.Count(msg, "あ") != 300 || !strings.Contains(msg, "続きは hcq get") {
		t.Fatalf("msg = %s", msg)
	}
}

func TestMessageUsesDirWhenNoOrg(t *testing.T) {
	it := queue.Item{ID: "x", Answer: &queue.Answer{Action: "ack"}}
	reg := &queue.Registry{Dir: "/tmp/my queue"}
	st, err := reg.Store("")
	if err != nil {
		t.Fatal(err)
	}
	msg := Message(it, st.Ref)
	if !strings.Contains(msg, "hcq get x --dir '/tmp/my queue'") {
		t.Fatalf("msg = %s", msg)
	}
}

func TestAnswerNeedsExistingOrg(t *testing.T) {
	svc, _, it := setup(t)
	if _, err := svc.Answer(context.Background(), "inari111", it.ID, queue.Answer{Action: "choose", Choice: "A"}); !errors.Is(err, queue.ErrNoQueue) {
		t.Fatalf("err = %v", err)
	}
}

// 送っている途中でプロセスが終わり、pending のまま残った回答は送り直す。
// 送っている最中のもの（pending になったばかり）は、二重に送らないよう送り直さない
func TestRedeliverAbandonedPending(t *testing.T) {
	svc, fs, it := setup(t)
	st, _ := svc.Queues.Store("acme")
	fresh, err := st.Add(queue.AddInput{Type: "fyi", Priority: "P2", Area: "v2", From: "acme-lead-v2", Title: "送っている最中"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Answer(fresh.ID, queue.Answer{Action: "ack"}); err != nil {
		t.Fatal(err)
	}
	st.Now = func() time.Time { return time.Now().Add(-time.Hour) }
	if _, err := st.Answer(it.ID, queue.Answer{Action: "choose", Choice: "A"}); err != nil {
		t.Fatal(err)
	}

	left, err := svc.RedeliverAll(context.Background(), "acme")
	if err != nil || left != 0 || len(fs.sent) != 1 || !strings.Contains(fs.sent[0], it.ID) {
		t.Fatalf("left = %d err = %v sent = %q", left, err, fs.sent)
	}
}

// 回答の記録（decisions.jsonl）に足せなくても、回答は書けているので依頼元に送る。送らないと回答が届かない
func TestAnswerDeliversWhenDecisionLogFails(t *testing.T) {
	svc, fs, it := setup(t)
	st, _ := svc.Queues.Store("acme")
	if err := os.WriteFile(filepath.Join(st.Dir, "decisions.jsonl"), nil, 0o400); err != nil {
		t.Fatal(err)
	}
	got, err := svc.Answer(context.Background(), "acme", it.ID, queue.Answer{Action: "choose", Choice: "A"})
	if !errors.Is(err, queue.ErrNotRecorded) {
		t.Fatalf("err = %v", err)
	}
	if got.Status != queue.StatusAnswered || got.Delivery.State != queue.DeliveryDelivered || len(fs.sent) != 1 {
		t.Fatalf("got = %+v sent = %q", got, fs.sent)
	}
}
