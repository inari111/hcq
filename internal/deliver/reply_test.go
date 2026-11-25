package deliver

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/inari111/hcq/internal/queue"
)

func TestReplyDeliversCommentMessage(t *testing.T) {
	svc, fs, it := setup(t)
	got, err := svc.Reply(context.Background(), "acme", it.ID, "B だと SQL は何本？\n手順も見たい。", "tui")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != queue.StatusOpen || got.Turn != queue.TurnAgent || got.Delivery.State != queue.DeliveryDelivered {
		t.Fatalf("got status %s turn %s delivery %+v", got.Status, got.Turn, got.Delivery)
	}
	if len(fs.sent) != 1 {
		t.Fatalf("sent = %v", fs.sent)
	}
	msg := fs.sent[0]
	for _, want := range []string{
		"acme-lead-v2: hcq " + it.ID + " にコメント（回答ではない。項目は開いたまま）: B だと SQL は何本？ 手順も見たい。",
		"hcq get " + it.ID + " --org acme で読んで対応し",
		`hcq reply ` + it.ID + ` --org acme --message "<返事>" で送る`,
		"close はしない",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("配達文に %q が無い: %s", want, msg)
		}
	}
	if strings.Contains(msg, "。。") || strings.Contains(msg, "\n") {
		t.Errorf("配達文に「。。」か改行がある: %q", msg)
	}
}

func TestMessageDoesNotDoublePeriod(t *testing.T) {
	it := queue.Item{ID: "x", Answer: &queue.Answer{Action: "approve", Comment: "よい。"}}
	if got := Message(it, "--org acme"); strings.Contains(got, "。。") || !strings.Contains(got, "コメント: よい。詳細は") {
		t.Fatalf("Message = %q", got)
	}
	it.Answer.Comment = "ok."
	if got := Message(it, "--org acme"); !strings.Contains(got, "コメント: ok。詳細は") {
		t.Fatalf("Message = %q", got)
	}
	it.Answer.Comment = "B は何本？"
	if got := Message(it, "--org acme"); !strings.Contains(got, "コメント: B は何本？詳細は") {
		t.Fatalf("Message = %q", got)
	}
	it.Answer.Comment = ""
	if got := Message(it, "--org acme"); !strings.Contains(got, "approve。詳細は") {
		t.Fatalf("コメントなしの Message = %q", got)
	}
}

func TestRedeliverUndeliveredReply(t *testing.T) {
	svc, fs, it := setup(t)
	fs.err = errors.New("exit 3")
	got, err := svc.Reply(context.Background(), "acme", it.ID, "返す", "web")
	if err != nil || got.Delivery.State != queue.DeliveryUndelivered {
		t.Fatalf("got %+v err %v", got.Delivery, err)
	}
	// 1 件ずつ
	fs.err = nil
	got, err = svc.Redeliver(context.Background(), "acme", it.ID)
	if err != nil || got.Delivery.State != queue.DeliveryDelivered || got.Delivery.Attempts != 2 {
		t.Fatalf("Redeliver = %+v err %v", got.Delivery, err)
	}
	if !strings.Contains(fs.sent[len(fs.sent)-1], "にコメント") {
		t.Fatalf("送り直した文 = %s", fs.sent[len(fs.sent)-1])
	}
}

func TestRedeliverAllIncludesReplies(t *testing.T) {
	svc, fs, it := setup(t)
	st, _ := svc.Queues.Store("acme")
	other, err := st.Add(queue.AddInput{Type: "fyi", Priority: "P3", Area: "v2", From: "acme-lead-v2", Title: "報告"})
	if err != nil {
		t.Fatal(err)
	}
	fs.err = errors.New("exit 3")
	svc.Reply(context.Background(), "acme", it.ID, "返す", "tui")
	svc.Answer(context.Background(), "acme", other.ID, queue.Answer{Action: "ack"})
	fs.err = nil
	fs.sent = nil
	left, err := svc.RedeliverAll(context.Background(), "acme")
	if err != nil || left != 0 || len(fs.sent) != 2 {
		t.Fatalf("left %d err %v sent %v", left, err, fs.sent)
	}
}

func TestRedeliverSkipsWhenNotUndelivered(t *testing.T) {
	svc, _, it := setup(t)
	if _, err := svc.Redeliver(context.Background(), "acme", it.ID); err == nil {
		t.Fatal("未回答・打ち返しなしの項目が送り直しの対象になった")
	}
}
