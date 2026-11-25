package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/inari111/hcq/internal/request"
)

// 進行中の依頼の詳細に、出来事を新しい順に並べたタイムラインが出る（子の状態・やり取り・項目・作成）
func TestRequestDetailTimeline(t *testing.T) {
	d := dashSetup(t, 160, 40)
	st, _ := d.reg.Store("acme")
	if _, err := st.Reply(d.item.ID, "差分を見せて", "tui"); err != nil {
		t.Fatal(err)
	}
	d.reload(t)
	d.selectRequest(t, "記事 API の移行")
	v := d.m.plain()
	checkSize(t, d.m.render(), 160, 40)
	want := []string{
		"タイムライン（新しい順）",
		"打ち返し  あなた  差分を見せて · published_at を移すか",
		"項目      acme  P1 decision を出した · published_at を移すか",
		"作成      依頼を作った: 記事 API の移行",
		"子        acme-migrate  working",
	}
	for _, w := range want {
		if !strings.Contains(v, w) {
			t.Errorf("タイムラインに %q が無い:\n%s", w, v)
		}
	}
	// 子の状態（90 分前）が、さっきの打ち返しより下に出る（新しい順）
	if i, j := strings.Index(v, "打ち返し"), strings.Index(v, "子        acme-migrate"); i < 0 || j < i {
		t.Errorf("新しい順に並んでいない:\n%s", v)
	}
}

// タイムラインでは 1 行に切るので、メモは今までどおりメモの節に全文で出す
func TestRequestDetailKeepsFullNotes(t *testing.T) {
	d := dashSetup(t, 120, 50)
	rs, _ := d.src.Requests("acme")
	long := strings.Repeat("段階 2 は両方に書く形で進め、", 4) + "最後まで読める"
	if _, err := rs.Set(d.reqs["記事 API の移行"], request.SetInput{Note: long}); err != nil {
		t.Fatal(err)
	}
	d.reload(t)
	d.selectRequest(t, "記事 API の移行")
	v := d.m.plain()
	checkSize(t, d.m.render(), 120, 50)
	if !strings.Contains(v, "│ メモ ") {
		t.Errorf("メモの節が無い:\n%s", v)
	}
	if !strings.Contains(v, "最後まで読める") {
		t.Errorf("メモの全文が出ない:\n%s", v)
	}
	if !strings.Contains(v, "タイムライン（新しい順）") {
		t.Errorf("タイムラインが無い:\n%s", v)
	}
}

// 多いときは新しい timelineLimit 件だけ出し、残りの数を出す
func TestRequestDetailTimelineLimit(t *testing.T) {
	d := dashSetup(t, 120, 60)
	rs, _ := d.src.Requests("acme")
	id := d.reqs["ログイン不具合の調査"]
	for i := range 12 {
		if _, err := rs.Set(id, request.SetInput{Note: fmt.Sprintf("メモ %02d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	d.reload(t)
	d.selectRequest(t, "ログイン不具合の調査")
	_, v, ok := strings.Cut(d.m.plain(), "タイムライン（新しい順）")
	if !ok {
		t.Fatalf("タイムラインが無い:\n%s", d.m.plain())
	}
	// 12 件のメモと作成で 13 件。10 件出して、残り 3 件（メモの節には全部出るので、タイムラインの部分だけを見る）
	if !strings.Contains(v, "メモ 11") || strings.Contains(v, "メモ 01") || !strings.Contains(v, "ほか 3 件") {
		t.Errorf("新しい 10 件と「ほか 3 件」が出ない:\n%s", v)
	}
}

// 1 列で詳細を開いたときも、列の幅に収まる
func TestRequestDetailTimelineColumn(t *testing.T) {
	d := dashSetup(t, 70, 50)
	st, _ := d.reg.Store("acme")
	if _, err := st.Reply(d.item.ID, strings.Repeat("とても長い打ち返し", 10), "tui"); err != nil {
		t.Fatal(err)
	}
	d.reload(t)
	d.selectRequest(t, "記事 API の移行")
	d.key(t, "enter")
	v := d.m.render()
	checkSize(t, v, 70, 50)
	if !strings.Contains(d.m.plain(), "タイムライン") {
		t.Errorf("1 列の詳細にタイムラインが無い:\n%s", d.m.plain())
	}
}
