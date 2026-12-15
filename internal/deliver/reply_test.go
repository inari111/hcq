package deliver

import (
	"context"
	"errors"
	"strings"
	"sync"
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

// 待ち受けが司令塔に知らせる文は、hc send の配達文と同じ形にする。
// 項目の from が知らせる相手と違えば（子が自分の名前を from にして足した項目）、id のあとに元の from を書く
func TestWaitMessage(t *testing.T) {
	answered := queue.Item{ID: "x", From: "acme", Answer: &queue.Answer{Action: "approve"}}
	if got, want := WaitMessage(answered, "--org acme", "acme"), Message(answered, "--org acme"); got != want {
		t.Fatalf("from が知らせる相手と同じ: WaitMessage = %q, Message = %q", got, want)
	}

	answered.From = "acme-agent-docs"
	got := WaitMessage(answered, "--org acme", "acme")
	if want := "hcq x（from: acme-agent-docs）に回答: approve。詳細は hcq get x --org acme で読み"; !strings.HasPrefix(got, want) {
		t.Fatalf("回答: %q が %q で始まらない", got, want)
	}

	commented := queue.Item{ID: "y", From: "acme-agent-docs", Thread: []queue.ThreadEntry{{Role: queue.RoleUser, Text: "差分を見せて"}}}
	got = WaitMessage(commented, "--org acme", "acme")
	if want := "hcq y（from: acme-agent-docs）にコメント（回答ではない。項目は開いたまま）: 差分を見せて。hcq get y --org acme で読んで"; !strings.HasPrefix(got, want) {
		t.Fatalf("コメント: %q が %q で始まらない", got, want)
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

// slowFirstSender は、1 通目を release が閉じるまで送り終えず、成功にする。2 通目からは err で失敗させる
type slowFirstSender struct {
	mu               sync.Mutex
	n                int
	started, release chan struct{}
	err              error
}

func (s *slowFirstSender) Send(context.Context, string, string) error {
	s.mu.Lock()
	s.n++
	n := s.n
	s.mu.Unlock()
	if n == 1 {
		close(s.started)
		<-s.release
		return nil
	}
	return s.err
}

// 打ち返しを送っている間に回答し、回答だけが届かなかった。後から終わった打ち返しの結果で、
// 回答の「未配達」を「届いた」に書き換えない。書き換えると、回答は送り直しの対象から外れて届かない
func TestLateReplyResultKeepsAnswerUndelivered(t *testing.T) {
	svc, _, it := setup(t)
	ss := &slowFirstSender{started: make(chan struct{}), release: make(chan struct{}), err: errors.New("exit 3 not_found")}
	svc.Sender = ss
	replied := make(chan error, 1)
	go func() {
		_, err := svc.Reply(context.Background(), "acme", it.ID, "B の SQL は？", "tui")
		replied <- err
	}()
	<-ss.started
	if _, err := svc.Answer(context.Background(), "acme", it.ID, queue.Answer{Action: "choose", Choice: "A"}); err != nil {
		t.Fatal(err)
	}
	close(ss.release)
	if err := <-replied; err != nil {
		t.Fatal(err)
	}

	st, _ := svc.Queues.Store("acme")
	got, _, _ := st.Get(it.ID)
	if got.Delivery.State != queue.DeliveryUndelivered {
		t.Fatalf("delivery = %+v", got.Delivery)
	}
}

// 打ち返しを送り直している間に AI が返事をすると、配達の印は消える（返事が来たので届いている）。
// 送り直しの結果は、その項目を届いたものとして数える
func TestRedeliverWhenAgentRepliesMidSend(t *testing.T) {
	svc, fs, it := setup(t)
	fs.err = errors.New("exit 3 not_found")
	if _, err := svc.Reply(context.Background(), "acme", it.ID, "B の SQL は？", "tui"); err != nil {
		t.Fatal(err)
	}
	ss := &slowFirstSender{started: make(chan struct{}), release: make(chan struct{})}
	svc.Sender = ss
	type result struct {
		left int
		err  error
	}
	done := make(chan result, 1)
	go func() {
		left, err := svc.RedeliverAll(context.Background(), "acme")
		done <- result{left, err}
	}()
	<-ss.started
	st, _ := svc.Queues.Store("acme")
	if _, err := st.AgentReply(it.ID, queue.ReplyInput{Message: "2 本"}); err != nil {
		t.Fatal(err)
	}
	close(ss.release)
	if got := <-done; got.err != nil || got.left != 0 {
		t.Fatalf("left = %d err = %v", got.left, got.err)
	}
}
