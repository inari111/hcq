package wait

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/inari111/hcq/internal/queue"
	"github.com/inari111/hcq/internal/request"
)

// newOrg は、Rex で動く org（acme。キューと依頼の記録がある）を作る
func newOrg(t *testing.T) *queue.Registry {
	t.Helper()
	root := t.TempDir()
	for _, d := range []string{"acme/queue", "acme/requests"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "acme", "rex"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return &queue.Registry{Root: root}
}

func config(reg *queue.Registry) Config {
	return Config{
		Queues: reg, Org: "acme", To: "acme",
		Policy: queue.AnnouncePolicy{Every: time.Hour, Max: 3},
		Poll:   5 * time.Millisecond, LockRetry: 20 * time.Millisecond,
	}
}

func store(t *testing.T, reg *queue.Registry) *queue.Store {
	t.Helper()
	st, err := reg.Store("acme")
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func addItem(t *testing.T, st *queue.Store) queue.Item {
	t.Helper()
	it, err := st.Add(queue.AddInput{
		Type: "decision", Priority: "P1", Area: "blog", From: "acme", Title: "published_at を移すか",
		Options: []queue.Option{{Key: "A", Label: "そのまま"}, {Key: "B", Label: "移す"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return it
}

func answer(t *testing.T, st *queue.Store, id string) {
	t.Helper()
	if _, err := st.Answer(id, queue.Answer{Action: "choose", Choice: "A"}); err != nil {
		t.Fatal(err)
	}
}

func requests(t *testing.T, reg *queue.Registry) *request.Store {
	t.Helper()
	dir, err := reg.RequestsDir("acme")
	if err != nil {
		t.Fatal(err)
	}
	st, err := request.Open(dir, "acme")
	if err != nil {
		t.Fatal(err)
	}
	st.Rex = true
	return st
}

func state(t *testing.T, st *queue.Store, id string) string {
	t.Helper()
	it, _, err := st.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return it.Delivery.State
}

// 起動した時点で知らせる番のものがあれば、待たずに知らせる。項目への回答と、依頼を閉じた知らせを 1 件 1 行で返す
func TestRunAnnouncesWhatIsPendingAtStart(t *testing.T) {
	reg := newOrg(t)
	st := store(t, reg)
	it := addItem(t, st)
	answer(t, st, it.ID)
	rs := requests(t, reg)
	r, _ := rs.Add(request.AddInput{Title: "記事 API の移行"})
	if _, err := rs.Close(t.Context(), nil, r.ID, "tui"); err != nil {
		t.Fatal(err)
	}

	lines, err := Run(t.Context(), config(reg))
	if err != nil || len(lines) != 2 {
		t.Fatalf("lines = %q err = %v", lines, err)
	}
	if want := "hcq " + it.ID + " に回答: choose A（そのまま）。詳細は hcq get " + it.ID + " --org acme で読み"; !strings.HasPrefix(lines[0], want) {
		t.Errorf("項目の行 = %q", lines[0])
	}
	if want := "hcq 依頼 " + r.ID + "（記事 API の移行）をユーザーが閉じた"; !strings.HasPrefix(lines[1], want) || !strings.Contains(lines[1], "hcq req ack "+r.ID+" --org acme") {
		t.Errorf("依頼の行 = %q", lines[1])
	}
	if got := state(t, st, it.ID); got != queue.DeliveryAnnounced {
		t.Errorf("項目の届け = %q", got)
	}
	if got, _ := rs.Get(r.ID); got.Delivery.State != request.DeliveryAnnounced || got.Delivery.Attempts != 1 {
		t.Errorf("依頼の届け = %+v", got.Delivery)
	}
	// 知らせたものは、間隔が空くまで知らせ直さない。次の待ち受けは待ち続ける
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Millisecond)
	defer cancel()
	if lines, err := Run(ctx, config(reg)); err != nil || len(lines) != 0 {
		t.Fatalf("続けて起動した待ち受け: lines = %q err = %v", lines, err)
	}
}

// 子が自分の名前を from にして足した項目の回答も、org の司令塔に知らせる。行には元の from を書く。
// 子は回答より先に終わっていることが多いので、司令塔に知らせないと、回答がだれにも届かない。
// 待ち受けより前に回答して pending のまま残っていた項目も、最初の見回りで知らせる
func TestRunAnnouncesChildItemToCommander(t *testing.T) {
	reg := newOrg(t)
	st := store(t, reg)
	it, err := st.Add(queue.AddInput{Type: "review", Priority: "P1", Area: "docs", From: "acme-agent-docs", Title: "手順書を見て"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Answer(it.ID, queue.Answer{Action: "approve"}); err != nil {
		t.Fatal(err)
	}

	lines, err := Run(t.Context(), config(reg))
	if err != nil || len(lines) != 1 {
		t.Fatalf("lines = %q err = %v", lines, err)
	}
	if want := "hcq " + it.ID + "（from: acme-agent-docs）に回答: approve。詳細は hcq get " + it.ID + " --org acme で読み"; !strings.HasPrefix(lines[0], want) {
		t.Errorf("項目の行 = %q", lines[0])
	}
	if got := state(t, st, it.ID); got != queue.DeliveryAnnounced {
		t.Errorf("項目の届け = %q", got)
	}
	// 知らせを受けた司令塔（HCQ_FROM は org と同じ名前）が hcq get で読んだら、届いたことにする
	if _, err := st.MarkRead(it.ID, "acme"); err != nil {
		t.Fatal(err)
	}
	if got := state(t, st, it.ID); got != queue.DeliveryDelivered {
		t.Errorf("読んだあとの届け = %q", got)
	}
}

// 待っているあいだに付いた回答を知らせて終わる
func TestRunWaitsForAnswer(t *testing.T) {
	reg := newOrg(t)
	st := store(t, reg)
	it := addItem(t, st)
	type result struct {
		lines []string
		err   error
	}
	done := make(chan result, 1)
	go func() {
		lines, err := Run(t.Context(), config(reg))
		done <- result{lines, err}
	}()
	select {
	case r := <-done:
		t.Fatalf("回答の前に終わった: %+v", r)
	case <-time.After(40 * time.Millisecond):
	}
	// 待ち受けが動いているあいだは、画面が「動いていない org」に出さない
	if got := reg.WaitStopped(""); len(got) != 0 {
		t.Fatalf("待っているあいだの WaitStopped = %v", got)
	}
	answer(t, st, it.ID)
	select {
	case r := <-done:
		if r.err != nil || len(r.lines) != 1 || !strings.Contains(r.lines[0], it.ID+" に回答") {
			t.Fatalf("result = %+v", r)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("回答が付いても終わらない")
	}
	// 終わった待ち受けは、ロックを残さない
	if got := reg.WaitStopped(""); len(got) != 1 {
		t.Fatalf("終わったあとの WaitStopped = %v", got)
	}
}

// 同じ org の待ち受けが先に動いていたら、何も知らせずに終わる
func TestRunLeavesWhenAnotherWaitHoldsLock(t *testing.T) {
	reg := newOrg(t)
	st := store(t, reg)
	it := addItem(t, st)
	answer(t, st, it.ID)
	unlock, ok, err := queue.TryLock(reg.WaitLock("acme"))
	if err != nil || !ok {
		t.Fatalf("ok = %v err = %v", ok, err)
	}
	defer unlock()
	if lines, err := Run(t.Context(), config(reg)); err != nil || len(lines) != 0 {
		t.Fatalf("lines = %q err = %v", lines, err)
	}
	if got := state(t, st, it.ID); got != queue.DeliveryPending {
		t.Fatalf("ロックを取れなかった待ち受けが届けを書いた: %q", got)
	}
}

// 画面が待ち受けの有無を確かめている一瞬に起動しても、もう一度試して待ち始める
func TestRunRetriesLockOnce(t *testing.T) {
	reg := newOrg(t)
	st := store(t, reg)
	it := addItem(t, st)
	answer(t, st, it.ID)
	unlock, ok, err := queue.TryLock(reg.WaitLock("acme"))
	if err != nil || !ok {
		t.Fatalf("ok = %v err = %v", ok, err)
	}
	c := config(reg)
	c.LockRetry = 200 * time.Millisecond
	time.AfterFunc(20*time.Millisecond, unlock)
	if lines, err := Run(t.Context(), c); err != nil || len(lines) != 1 {
		t.Fatalf("lines = %q err = %v", lines, err)
	}
}

// 起動した Claude Code がいなくなったら、知らせるものが無くても終わる
func TestRunStopsWhenParentIsGone(t *testing.T) {
	reg := newOrg(t)
	c := config(reg)
	var gone atomic.Bool
	c.ParentGone = gone.Load
	done := make(chan error, 1)
	go func() {
		_, err := Run(t.Context(), c)
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("親がいるのに終わった: %v", err)
	case <-time.After(40 * time.Millisecond):
	}
	gone.Store(true)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("親がいなくなっても終わらない")
	}
	if got := reg.WaitStopped(""); len(got) != 1 {
		t.Fatalf("ロックが残った: WaitStopped = %v", got)
	}
}

// 印の無い org では、何も知らせない（hc send で届ける org で、2 回届けない）。待っているあいだに印が無くなったときも終わる
func TestRunDoesNothingWithoutMarker(t *testing.T) {
	reg := newOrg(t)
	st := store(t, reg)
	marker := filepath.Join(reg.Root, "acme", "rex")
	parked := filepath.Join(reg.Root, "acme", "rex.parked")

	done := make(chan error, 1)
	go func() {
		_, err := Run(t.Context(), config(reg))
		done <- err
	}()
	time.Sleep(30 * time.Millisecond)
	if err := os.Rename(marker, parked); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("印が無くなっても終わらない")
	}

	it := addItem(t, st)
	answer(t, st, it.ID)
	if lines, err := Run(t.Context(), config(reg)); err != nil || len(lines) != 0 {
		t.Fatalf("印の無い org で知らせた: lines = %q err = %v", lines, err)
	}
	if got := state(t, st, it.ID); got != queue.DeliveryPending {
		t.Fatalf("印の無い org で届けを書いた: %q", got)
	}
}

func TestRunRejectsBadConfig(t *testing.T) {
	reg := newOrg(t)
	noTarget := config(reg)
	noTarget.To = ""
	if _, err := Run(t.Context(), noTarget); err == nil || !strings.Contains(err.Error(), "HCQ_FROM") {
		t.Errorf("宛先が無いとき: err = %v", err)
	}
	unknown := config(reg)
	unknown.Org = "nope"
	if _, err := Run(t.Context(), unknown); !errors.Is(err, queue.ErrNoQueue) {
		t.Errorf("無い org: err = %v", err)
	}
	dir := config(&queue.Registry{Dir: filepath.Join(reg.Root, "acme", "queue")})
	if _, err := Run(t.Context(), dir); err == nil || !strings.Contains(err.Error(), "--dir") {
		t.Errorf("--dir のとき: err = %v", err)
	}
}

// 依頼の記録だけがある org（キューが無い）でも、閉じた知らせを出す
func TestRunWithRequestsOnly(t *testing.T) {
	reg := newOrg(t)
	if err := os.Rename(filepath.Join(reg.Root, "acme", "queue"), filepath.Join(reg.Root, "acme", "queue.parked")); err != nil {
		t.Fatal(err)
	}
	rs := requests(t, reg)
	r, _ := rs.Add(request.AddInput{Title: "hcq の改善"})
	if _, err := rs.Close(t.Context(), nil, r.ID, "web"); err != nil {
		t.Fatal(err)
	}
	lines, err := Run(t.Context(), config(reg))
	if err != nil || len(lines) != 1 || !strings.Contains(lines[0], r.ID) {
		t.Fatalf("lines = %q err = %v", lines, err)
	}
}
