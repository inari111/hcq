package overview

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/inari111/hcq/internal/hc"
	"github.com/inari111/hcq/internal/plan"
	"github.com/inari111/hcq/internal/queue"
	"github.com/inari111/hcq/internal/request"
)

type fakeSender struct {
	err  error
	sent []string
}

func (f *fakeSender) Send(_ context.Context, to, msg string) error {
	f.sent = append(f.sent, to+": "+msg)
	return f.err
}

// newSource は acme（queue と requests）、inari111（requests だけ）、blog（queue だけ）を作る
func newSource(t *testing.T) (*Source, *hc.Fake, *fakeSender) {
	t.Helper()
	root, src := t.TempDir(), t.TempDir()
	for _, d := range []string{"acme/queue", "acme/requests", "inari111/requests", "blog/queue"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	f, snd := &hc.Fake{}, &fakeSender{}
	return &Source{
		Queues: &queue.Registry{Root: root},
		Plans:  &plan.Scanner{Src: src, Root: root},
		HC:     f,
		Sender: snd,
	}, f, snd
}

func mustAdd(t *testing.T, s *Source, org, title string) request.Request {
	t.Helper()
	st, err := s.Requests(org)
	if err != nil {
		t.Fatal(err)
	}
	r, err := st.Add(request.AddInput{Title: title})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestRequestOrgs(t *testing.T) {
	s, _, _ := newSource(t)
	if orgs, err := s.RequestOrgs(); err != nil || strings.Join(orgs, ",") != "acme,inari111" {
		t.Fatalf("orgs = %v err = %v", orgs, err)
	}
	if _, err := s.Requests("blog"); !errors.Is(err, queue.ErrNoRequests) {
		t.Fatalf("err = %v", err)
	}
}

// あなたの番は、紐づいた項目のうちユーザーの番のものだけを数える（AI 対応中・回答済みは数えない）
func TestLoadRequestsCountsUserTurnOnly(t *testing.T) {
	s, f, _ := newSource(t)
	r := mustAdd(t, s, "acme", "記事 API の移行")
	q, _ := s.Queues.Store("acme")
	in := queue.AddInput{Type: "review", Priority: "P2", Area: "blog", Title: "計画を見てほしい"}
	mine, _ := q.Add(in)
	ai, _ := q.Add(in)
	done, _ := q.Add(in)
	if _, err := q.Reply(ai.ID, "差分を見せて", "tui"); err != nil {
		t.Fatal(err)
	}
	if _, err := q.Answer(done.ID, queue.Answer{Action: "approve", Via: "cli"}); err != nil {
		t.Fatal(err)
	}
	st, _ := s.Requests("acme")
	for _, id := range []string{mine.ID, ai.ID, done.ID, "20261115-0000-gone-01"} {
		if _, err := st.LinkItem(r.ID, id); err != nil {
			t.Fatal(err)
		}
	}
	f.Terminals = []hc.Terminal{{Address: "t1", Name: "acme-migrate", State: "live", Status: "working",
		Labels: map[string]string{"org": "acme", request.LabelKey: r.ID}}}

	b, err := s.LoadRequests(context.Background(), "acme", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Requests) != 1 {
		t.Fatalf("requests = %+v", b.Requests)
	}
	v := b.Requests[0]
	if v.UserTurn != 1 || v.View != request.ViewYourTurn || v.ViewLabel != "あなたの番" || len(v.Items) != 3 ||
		len(v.Children) != 1 || v.Children[0].Name != "acme-migrate" || b.HCError != "" {
		t.Fatalf("view = %+v", v)
	}

	// 自分の番の項目に回答すると、AI 対応中の 1 件だけが残り、あなたの番ではなくなる
	if _, err := q.Answer(mine.ID, queue.Answer{Action: "approve", Via: "cli"}); err != nil {
		t.Fatal(err)
	}
	b, _ = s.LoadRequests(context.Background(), "acme", false)
	if v := b.Requests[0]; v.UserTurn != 0 || v.View != request.StateWorking {
		t.Fatalf("view = %+v", v)
	}
}

func TestLoadRequestsAllOrgsAndHCError(t *testing.T) {
	s, f, _ := newSource(t)
	mustAdd(t, s, "acme", "記事 API の移行")
	mustAdd(t, s, "inari111", "hcq の改善")
	f.Err = errors.New("hc が無い")
	now := time.Now().Add(3 * time.Hour)
	s.Now = func() time.Time { return now }

	b, err := s.LoadRequests(context.Background(), "", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Requests) != 2 || b.Requests[0].Org != "acme" || b.Requests[1].Org != "inari111" || b.HCError != "hc が無い" {
		t.Fatalf("board = %+v", b)
	}
	// hc から読めないときは要確認にしない
	if b.Requests[0].View != request.StateWorking {
		t.Fatalf("view = %s", b.Requests[0].View)
	}

	s.HC = nil
	b, _ = s.LoadRequests(context.Background(), "inari111", false)
	if len(b.Requests) != 1 || b.HCError == "" {
		t.Fatalf("HC が nil: %+v", b)
	}
	if _, err := s.LoadRequests(context.Background(), "blog", false); !errors.Is(err, queue.ErrNoRequests) {
		t.Fatalf("err = %v", err)
	}
}

func TestCloseRequest(t *testing.T) {
	s, _, snd := newSource(t)
	r := mustAdd(t, s, "inari111", "hcq の改善")
	got, err := s.CloseRequest(context.Background(), "inari111", r.ID, "web")
	if err != nil || got.State != request.StateDone || got.Delivery.State != request.DeliveryDelivered {
		t.Fatalf("close = %+v err = %v", got, err)
	}
	if len(snd.sent) != 1 || !strings.HasPrefix(snd.sent[0], "inari111: hcq 依頼 "+r.ID+"（hcq の改善）をユーザーが閉じた") {
		t.Fatalf("sent = %q", snd.sent)
	}
	// 送れなかったら印を残し、送り直せる
	r2 := mustAdd(t, s, "inari111", "別の依頼")
	snd.err = errors.New("not_found")
	got, err = s.CloseRequest(context.Background(), "inari111", r2.ID, "tui")
	if err != nil || !got.Undelivered() {
		t.Fatalf("close = %+v err = %v", got, err)
	}
	// 未配達のあいだは、done でも既定の一覧に出す（送り直せるように）。届いた r は出さない
	b, _ := s.LoadRequests(context.Background(), "inari111", false)
	if len(b.Requests) != 1 || b.Requests[0].ID != r2.ID || !b.Requests[0].Undelivered() || b.Requests[0].ViewLabel != "完了" {
		t.Fatalf("未配達の依頼が既定の一覧に無い: %+v", b.Requests)
	}
	snd.err = nil
	got, err = s.RedeliverRequest(context.Background(), "inari111", r2.ID)
	if err != nil || got.Undelivered() || len(snd.sent) != 3 {
		t.Fatalf("redeliver = %+v err = %v sent = %d", got, err, len(snd.sent))
	}
	b, _ = s.LoadRequests(context.Background(), "inari111", false)
	if len(b.Requests) != 0 {
		t.Fatalf("閉じた依頼が既定の一覧に残った: %+v", b.Requests)
	}
}

func TestLoadPlans(t *testing.T) {
	s, _, _ := newSource(t)
	md := func(org, repo, folder, body string) {
		p := filepath.Join(s.Plans.Src, org, repo, "plans", folder, folder+".md")
		os.MkdirAll(filepath.Dir(p), 0o700)
		os.WriteFile(p, []byte(body), 0o600)
	}
	md("Acme", "api", "20261115-move", "# 移行\n\n## TODO\n\n- [ ] 段階 1\n")
	md("inari111", "web", "20261115-old", "# 古い\n\n## TODO\n\n- [x] 済み\n")
	md("other", "web", "20261115-x", "# 一覧に無い org\n\n## TODO\n\n- [ ] x\n")

	ps, err := s.LoadPlans("", false)
	if err != nil || len(ps) != 1 || ps[0].Org != "acme" {
		t.Fatalf("plans = %+v err = %v", ps, err)
	}
	ps, _ = s.LoadPlans("", true)
	if len(ps) != 2 {
		t.Fatalf("all = %+v", ps)
	}
	s.Plans = nil
	if ps, err := s.LoadPlans("acme", true); err != nil || ps != nil {
		t.Fatalf("Plans が nil: %+v %v", ps, err)
	}
}

// 既定の一覧（済んだ依頼を出さない）でも、済んだ依頼の子は紐づかない子に出さない。
// 当たらない id の子だけを出す
func TestLoadRequestsUnlinkedJudgesAgainstAllRequests(t *testing.T) {
	s, f, _ := newSource(t)
	done := mustAdd(t, s, "inari111", "済んだ依頼")
	if _, err := s.CloseRequest(context.Background(), "inari111", done.ID, "tui"); err != nil {
		t.Fatal(err)
	}
	f.Terminals = []hc.Terminal{
		{Address: "t1", Name: "inari111-old", State: "live", Labels: map[string]string{"org": "inari111", request.LabelKey: done.ID}},
		{Address: "t2", Name: "inari111-typo", State: "live", Labels: map[string]string{"org": "inari111", request.LabelKey: "20990101-0000-01"}},
	}
	b, err := s.LoadRequests(context.Background(), "inari111", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Unlinked) != 1 || b.Unlinked[0].Address != "t2" {
		t.Fatalf("unlinked = %+v", b.Unlinked)
	}
}
