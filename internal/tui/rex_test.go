package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/inari111/hcq/internal/queue"
	"github.com/inari111/hcq/internal/request"
)

// markRex は org を Rex で動く org にする（<Root>/<org>/rex を置く）
func markRex(t *testing.T, reg *queue.Registry, org string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(reg.Root, org, "rex"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// rexSetup は setup と同じ画面を、Rex で動く org（acme）で返す。返すキューは、印を読んだあとのもの
func rexSetup(t *testing.T, w, h int) (Model, *fakeSender, *queue.Store, queue.Item) {
	t.Helper()
	m, fs, _, it := setup(t, w, h)
	markRex(t, m.svc.Queues, "acme")
	st, err := m.svc.Queues.Store("acme")
	if err != nil || !st.Rex {
		t.Fatalf("Rex = %v err = %v", st.Rex, err)
	}
	return reload(t, m), fs, st, it
}

// 待ち受けが動いていない org は、見出しの下に出す。動いているあいだは出さない
func TestWaitStoppedBanner(t *testing.T) {
	m, _, _, _ := setup(t, 120, 40)
	if strings.Contains(m.plain(), "待ち受けが動いていない") {
		t.Fatalf("印の無い org で出た:\n%s", m.plain())
	}
	markRex(t, m.svc.Queues, "acme")
	m = reload(t, m)
	v := m.plain()
	if !strings.Contains(v, "待ち受けが動いていない: acme") {
		t.Fatalf("待ち受けが動いていない org が出ない:\n%s", v)
	}
	checkSize(t, v, 120, 40)

	// 狭い画面では、org の名前のあとで行を分け、文の終わりまで出す。画面の高さは超えない
	narrow := step(t, m, tea.WindowSizeMsg{Width: 60, Height: 24})
	v = narrow.plain()
	if !strings.Contains(v, "待ち受けが動いていない: acme") {
		t.Fatalf("狭い画面で、org の名前が切れた:\n%s", v)
	}
	flat := strings.NewReplacer("\n", "", " ", "").Replace(v)
	if !strings.Contains(flat, "回答は、司令塔の今のターンが終わると届く。司令塔が止まっているなら届かない") {
		t.Fatalf("狭い画面で、文が途中で切れた:\n%s", v)
	}
	checkSize(t, v, 60, 24)

	unlock, ok, err := queue.TryLock(m.svc.Queues.WaitLock("acme"))
	if err != nil || !ok {
		t.Fatalf("ok = %v err = %v", ok, err)
	}
	defer unlock()
	m = reload(t, m)
	if strings.Contains(m.plain(), "待ち受けが動いていない") {
		t.Fatalf("待ち受けが動いているのに出た:\n%s", m.plain())
	}
}

// Rex で動く org では、コメントを hc send で送らない。待ち受けが知らせる前・知らせたあとを、一覧と詳細に出す
func TestRexCommentShowsDeliveryProgress(t *testing.T) {
	m, fs, st, it := rexSetup(t, 120, 40)
	for _, k := range []string{"m", "差分を見せて"} {
		m = step(t, m, runes(k))
	}
	m = step(t, m, enter)
	if len(fs.sent) != 0 {
		t.Fatalf("hc send を呼んだ: %v", fs.sent)
	}
	m = reload(t, m)
	v := m.plain()
	for _, want := range []string{"[AI 対応中] 知らせる前", "司令塔には、待ち受け（hcq wait）がこれから知らせる"} {
		if !strings.Contains(v, want) {
			t.Errorf("知らせる前の画面に %q が無い:\n%s", want, v)
		}
	}

	if _, _, err := st.Announce(it.ID, "acme", queue.DefaultAnnouncePolicy()); err != nil {
		t.Fatal(err)
	}
	m = reload(t, m)
	v = m.plain()
	for _, want := range []string{"[AI 対応中] 司令塔が未読", "司令塔に知らせたが、まだ読まれていない（知らせ 1 回"} {
		if !strings.Contains(v, want) {
			t.Errorf("知らせたあとの画面に %q が無い:\n%s", want, v)
		}
	}

	if _, err := st.MarkRead(it.ID, "acme"); err != nil {
		t.Fatal(err)
	}
	m = reload(t, m)
	if v := m.plain(); strings.Contains(v, "司令塔が未読") || strings.Contains(v, "知らせる前") {
		t.Errorf("読まれたあとも印が残った:\n%s", v)
	}
}

// 回答した項目は、今までどおり既定の一覧から消える。知らせ直しても読まれないと、一覧に戻る。
// 届かなかった項目は、d で、待ち受けがもう一度知らせるように戻す
func TestRexAnsweredItemReturnsWhenStuck(t *testing.T) {
	m, fs, st, it := rexSetup(t, 120, 40)
	m = step(t, m, runes("1"))
	if len(fs.sent) != 0 || !strings.Contains(m.status, "回答した") {
		t.Fatalf("sent = %v status = %q", fs.sent, m.status)
	}
	m = reload(t, m)
	if !strings.Contains(m.plain(), "キューは空です") {
		t.Fatalf("回答した項目が既定の一覧に残った:\n%s", m.plain())
	}

	// 間隔を 0 にして、続けて知らせ直す
	again := queue.AnnouncePolicy{Max: 3}
	for range 2 {
		if _, _, err := st.Announce(it.ID, "acme", again); err != nil {
			t.Fatal(err)
		}
	}
	m = reload(t, m)
	v := m.plain()
	for _, want := range []string{"[answered] 司令塔が未読", "まだ読まれていない（知らせ 2 回"} {
		if !strings.Contains(v, want) {
			t.Errorf("知らせ直したあとの画面に %q が無い:\n%s", want, v)
		}
	}

	for range 2 {
		st.Announce(it.ID, "acme", again)
	}
	m = reload(t, m)
	v = m.plain()
	for _, want := range []string{"[answered] 未配達", "届いていない: " + queue.UnreadError + "（d で送り直す）"} {
		if !strings.Contains(v, want) {
			t.Errorf("あきらめたあとの画面に %q が無い:\n%s", want, v)
		}
	}
	m = step(t, m, runes("d"))
	if m.status != requeuedText || len(fs.sent) != 0 {
		t.Fatalf("d: status = %q sent = %v", m.status, fs.sent)
	}
	if got, _, _ := st.Get(it.ID); got.Delivery.State != queue.DeliveryPending {
		t.Fatalf("delivery = %+v", got.Delivery)
	}
}

// 子が自分の名前を from にして足した項目も、回答したら待ち受けが司令塔に知らせる。
// 回答した直後は既定の一覧から外れ、知らせ直しても読まれないと、司令塔宛ての項目と同じ印で一覧に戻る
func TestRexChildItemGoesToCommander(t *testing.T) {
	m, _, st, _ := rexSetup(t, 120, 40)
	child, err := st.Add(queue.AddInput{Type: "review", Priority: "P0", Area: "blog", From: "acme-agent-docs", Title: "子が出した項目"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Answer(child.ID, queue.Answer{Action: "approve", Via: "tui"}); err != nil {
		t.Fatal(err)
	}
	m = reload(t, m)
	if v := m.plain(); strings.Contains(v, "子が出した項目") {
		t.Fatalf("回答した直後に既定の一覧に残った:\n%s", v)
	}

	again := queue.AnnouncePolicy{Max: 3}
	for range 2 {
		if _, step, err := st.Announce(child.ID, "acme", again); err != nil || step != queue.StepAnnounce {
			t.Fatalf("step = %v err = %v", step, err)
		}
	}
	m = reload(t, m)
	m.selectItem(mustItem(t, st, child.ID))
	m = step(t, m, m.loadDetail()())
	v := m.plain()
	for _, want := range []string{"[answered] 司令塔が未読", "まだ読まれていない（知らせ 2 回"} {
		if !strings.Contains(v, want) {
			t.Errorf("画面に %q が無い:\n%s", want, v)
		}
	}
}

func mustItem(t *testing.T, st *queue.Store, id string) queue.Item {
	t.Helper()
	it, _, err := st.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return it
}

// Rex で動く org では、依頼を閉じても hc send で送らない。知らせ直しても読まれない依頼は、既定の一覧に印つきで残す
func TestRexCloseRequestWaitsForCommander(t *testing.T) {
	d := dashSetup(t, 120, 40)
	markRex(t, d.reg, "acme")
	d.reload(t)
	d.selectRequest(t, "ログイン不具合の調査")
	d.key(t, "x", "x")
	if len(d.sender.sent) != 0 || !strings.Contains(d.m.status, "待ち受けが知らせる") {
		t.Fatalf("sent = %v status = %q", d.sender.sent, d.m.status)
	}
	d.reload(t)
	if strings.Contains(d.m.plain(), "ログイン不具合の調査") {
		t.Fatalf("閉じた依頼が、知らせる前から既定の一覧に残った:\n%s", d.m.plain())
	}

	rs, err := d.src.Requests("acme")
	if err != nil || !rs.Rex {
		t.Fatalf("Rex = %v err = %v", rs.Rex, err)
	}
	id := d.reqs["ログイン不具合の調査"]
	again := queue.AnnouncePolicy{Max: 3}
	for range 2 {
		if _, _, err := rs.Announce(id, "acme", again); err != nil {
			t.Fatal(err)
		}
	}
	d.reload(t)
	d.selectRequest(t, "ログイン不具合の調査")
	v := d.m.plain()
	// 詳細の行は幅で折り返すので、折り返しの前までを見る
	for _, want := range []string{"ログイン不具合の調査  完了 · 司令塔が未読", "閉じたことを司令塔に知らせたが、司令塔がまだ片付けていない"} {
		if !strings.Contains(v, want) {
			t.Errorf("画面に %q が無い:\n%s", want, v)
		}
	}

	for range 2 {
		rs.Announce(id, "acme", again)
	}
	if r, _ := rs.Get(id); r.Delivery.State != request.DeliveryUndelivered {
		t.Fatalf("delivery = %+v", r.Delivery)
	}
	d.reload(t)
	d.selectRequest(t, "ログイン不具合の調査")
	d.key(t, "d")
	if d.m.status != requeuedText || len(d.sender.sent) != 0 {
		t.Fatalf("d: status = %q sent = %v", d.m.status, d.sender.sent)
	}
	if r, _ := rs.Get(id); r.Delivery.State != request.DeliveryPending || time.Since(r.Delivery.At) > time.Minute {
		t.Fatalf("delivery = %+v", r.Delivery)
	}
}
