package tui

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"

	"github.com/inari111/hcq/internal/queue"
)

// copied はテストの間、クリップボードの代わりに入れた文字を覚える
func copied(t *testing.T) *[]string {
	t.Helper()
	var got []string
	orig := clipboard
	clipboard = func(s string) error { got = append(got, s); return nil }
	t.Cleanup(func() { clipboard = orig })
	return &got
}

func (d *dash) esc(t *testing.T) {
	t.Helper()
	d.m = step(t, d.m, escKey)
}

func TestColumnShowsPanesAndDetail(t *testing.T) {
	for _, size := range [][2]int{{90, 50}, {60, 50}, {90, 34}, {99, 30}} {
		w, h := size[0], size[1]
		d := dashSetup(t, w, h)
		if d.m.layoutKind() != layoutColumn || !d.m.columnDetailShown() {
			t.Fatalf("%dx%d: 詳細つきの 1 列にならない: %v", w, h, d.m.layoutKind())
		}
		v := d.m.plain()
		checkSize(t, v, w, h)
		for _, want := range []string{"┌ 進行中 3", "┌ キュー  あなたの番 1", "┌ 詳細 · キュー  Enter で広げる", "記事 API の移行", "published_at を移すか", "[1] A: そのまま"} {
			if !strings.Contains(v, want) {
				t.Errorf("%dx%d: 画面に %q が無い:\n%s", w, h, want, v)
			}
		}
		if strings.Contains(v, "プラン") {
			t.Errorf("%dx%d: プランが既定で出ている:\n%s", w, h, v)
		}
		if !strings.Contains(v, "? キー") || !strings.Contains(v, "進行中 3") {
			t.Errorf("%dx%d: ヘッダーの件数かキーの案内が切れている:\n%s", w, h, strings.Join(strings.Split(v, "\n")[:2], "\n"))
		}
		// 詳細の区画は一番下にあり、全体の 4 割ほど
		lines := strings.Split(v, "\n")
		di := -1
		for i, l := range lines {
			if strings.HasPrefix(l, "┌ 詳細") {
				di = i
			}
			if strings.HasPrefix(l, "┌") && lipgloss.Width(l) != w {
				t.Errorf("%dx%d: 枠が幅いっぱいでない: %q", w, h, l)
			}
		}
		if dh := len(lines) - 1 - di; di < 0 || dh < h*3/10 {
			t.Errorf("%dx%d: 詳細の区画が小さい（%d 行目から）", w, h, di)
		}
	}
}

func TestColumnDetailFollowsSelection(t *testing.T) {
	d := dashSetupPlans(t, 90, 50)
	d.key(t, "V") // キュー → 進行中
	d.selectRequest(t, "記事 API の移行")
	v := d.m.plain()
	if !strings.Contains(v, "┌ 詳細 · 進行中") || !strings.Contains(v, "acme-migrate  working  段階 2 の実装") {
		t.Fatalf("進行中を選んでも詳細が追いかけない:\n%s", v)
	}
	d.key(t, "j")
	if r := d.m.selRequest(); r == nil || !strings.Contains(d.m.plain(), "依頼 "+r.ID) {
		t.Fatalf("j で選び直しても詳細が追いかけない:\n%s", d.m.plain())
	}
	d.key(t, "v", "v") // 進行中 → キュー → プラン
	if v := d.m.plain(); !strings.Contains(v, "┌ 詳細 · プラン") || !strings.Contains(v, "TODO 1/3") {
		t.Fatalf("v でプランに移っても詳細が追いかけない:\n%s", v)
	}
}

func TestColumnEnterExpandsAndEscReturns(t *testing.T) {
	d := dashSetup(t, 90, 50)
	d.key(t, "enter")
	if !d.m.open {
		t.Fatal("Enter で詳細が広がらない")
	}
	v := d.m.plain()
	checkSize(t, v, 90, 50)
	for _, want := range []string{"┌ 詳細 · キュー  Esc で一覧", "[1] A: そのまま", "1〜9 選ぶ"} {
		if !strings.Contains(v, want) {
			t.Errorf("広げた詳細に %q が無い:\n%s", want, v)
		}
	}
	if strings.Contains(v, "┌ 進行中") {
		t.Errorf("詳細を広げたのに区画が出ている:\n%s", v)
	}
	d.esc(t)
	if v := d.m.plain(); d.m.open || !strings.Contains(v, "┌ 進行中") || !strings.Contains(v, "Enter で広げる") {
		t.Fatalf("Esc でふだんの画面に戻らない:\n%s", v)
	}
}

func TestColumnAnswerKeysWorkInNormalView(t *testing.T) {
	d := dashSetup(t, 60, 50)
	d.key(t, "1")
	if got, _, _ := mustStore(t, d.reg).Get(d.item.ID); got.Status != queue.StatusAnswered {
		t.Fatalf("ふだんの画面で 1 が効かない: %s / %q", got.Status, d.m.status)
	}
	d.key(t, "V")
	d.selectRequest(t, "ログイン不具合の調査")
	d.key(t, "x")
	if len(d.sender.sent) != 0 {
		t.Fatal("x 1 回で閉じた")
	}
	d.key(t, "x")
	if len(d.sender.sent) != 1 {
		t.Fatalf("ふだんの画面で x x が効かない: %q", d.m.status)
	}
}

func TestColumnWithoutRoomForDetail(t *testing.T) {
	// 高さが足りないときは詳細の区画を出さない。詳細が見えないので、回答のキーは Enter で開いてから
	d := dashSetup(t, 60, 22)
	d.m.layout = LayoutColumn
	if d.m.layoutKind() != layoutColumn || d.m.columnDetailShown() {
		t.Fatalf("60x22 の column: kind %v detail %v", d.m.layoutKind(), d.m.columnDetailShown())
	}
	v := d.m.plain()
	checkSize(t, v, 60, 22)
	if strings.Contains(v, "詳細 ·") || !strings.Contains(v, "Enter で開く") {
		t.Fatalf("詳細を出さない 1 列になっていない:\n%s", v)
	}
	d.key(t, "1", "m")
	if got, _, _ := mustStore(t, d.reg).Get(d.item.ID); got.Status != queue.StatusOpen || d.m.mode != modeNormal || !strings.Contains(d.m.status, "Enter で詳細を開いてから") {
		t.Fatalf("詳細が見えないのに回答のキーが効いた: %s / %q", got.Status, d.m.status)
	}
	d.key(t, "enter", "1")
	if got, _, _ := mustStore(t, d.reg).Get(d.item.ID); got.Status != queue.StatusAnswered {
		t.Fatalf("開いた詳細で回答できない: %q", d.m.status)
	}
}

func TestColumnFoldsEmptyPanes(t *testing.T) {
	d := dashSetup(t, 90, 50)
	d.key(t, "]", "]") // all → acme → example（キューもプランも無い）
	d.reload(t)
	d.key(t, "V") // 進行中を選ぶ（キューは空なので畳まれる）
	v := d.m.plain()
	checkSize(t, v, 90, 50)
	for _, want := range []string{"─ キュー  あなたの番 0 · AI 対応中 0 ─", "┌ 進行中 1", "example の依頼", "┌ 詳細 · 進行中"} {
		if !strings.Contains(v, want) {
			t.Errorf("画面に %q が無い:\n%s", want, v)
		}
	}
	// 選んでいる区画は、空でも畳まない
	d.key(t, "v")
	if v := d.m.plain(); !strings.Contains(v, "この org はキューを使っていない") {
		t.Errorf("選んだ空の区画が畳まれた:\n%s", v)
	}
}

func TestColumnRequestCopy(t *testing.T) {
	d := dashSetup(t, 90, 50)
	got := copied(t)
	d.key(t, "V") // キュー → 進行中
	d.selectRequest(t, "記事 API の移行")
	d.key(t, "y")
	if len(*got) != 1 || (*got)[0] != "hc attach acme-migrate" {
		t.Fatalf("コピー = %v", *got)
	}
	if v := d.m.plain(); !strings.Contains(v, "y 子への hc attach をコピー") {
		t.Errorf("詳細に y の案内が無い:\n%s", v)
	}
}

func TestColumnJKScrollsWhileOpen(t *testing.T) {
	// 広げた詳細の中では、j / k は詳細を動かし、選んでいる項目は変えない
	d := dashSetup(t, 90, 50)
	d.key(t, "V") // 進行中
	d.selectRequest(t, "記事 API の移行")
	d.key(t, "enter")
	first := d.m.selReq
	d.key(t, "j")
	if !d.m.open || d.m.selReq != first {
		t.Fatalf("詳細の中で j が依頼を移した: open %v sel %s", d.m.open, d.m.selReq)
	}
	if !strings.Contains(d.m.plain(), "┌ 詳細 · 進行中") {
		t.Fatal("j の後に詳細が閉じた")
	}
	// Esc で一覧に戻れば、j で次の依頼に移る
	d.esc(t)
	d.key(t, "j")
	if d.m.open || d.m.selReq == first {
		t.Fatalf("一覧に戻っても j で次の依頼に移らない: open %v sel %s", d.m.open, d.m.selReq)
	}
	d.key(t, "enter", "v")
	if d.m.open {
		t.Fatal("区画を移っても詳細が開いたまま")
	}
}

func TestColumnPlanDetail(t *testing.T) {
	d := dashSetupPlans(t, 60, 50)
	got := copied(t)
	d.key(t, "v", "enter") // キュー → プラン
	v := d.m.plain()
	checkSize(t, v, 60, 50)
	for _, want := range []string{"┌ 詳細 · プラン", "TODO 1/3", "← 次", "o md を開く · y パスをコピー"} {
		if !strings.Contains(v, want) {
			t.Errorf("プランの詳細に %q が無い:\n%s", want, v)
		}
	}
	d.key(t, "y")
	if len(*got) != 1 || !strings.HasSuffix((*got)[0], "move.md") {
		t.Fatalf("コピー = %v", *got)
	}
}

func TestLayoutValues(t *testing.T) {
	cases := []struct {
		layout string
		w, h   int
		want   layoutKind
	}{
		{LayoutAuto, 120, 40, layoutWide},
		{LayoutAuto, 90, 50, layoutColumn},
		{LayoutAuto, 90, 24, layoutTabs},
		{LayoutWide, 90, 50, layoutWide},
		{LayoutWide, 120, 24, layoutTabs},
		{LayoutColumn, 160, 50, layoutColumn},
		{LayoutColumn, 60, 20, layoutColumn},
		{LayoutColumn, 60, 12, layoutTabs},
	}
	for _, c := range cases {
		d := dashSetup(t, c.w, c.h)
		d.m.layout = c.layout
		if got := d.m.layoutKind(); got != c.want {
			t.Errorf("%s %dx%d: %v, want %v", c.layout, c.w, c.h, got, c.want)
		}
		checkSize(t, d.m.plain(), c.w, c.h)
	}
}

func TestLayoutToggleKey(t *testing.T) {
	d := dashSetup(t, 120, 40)
	if d.m.layoutKind() != layoutWide {
		t.Fatal("120x40 の auto がダッシュボードでない")
	}
	d.key(t, "L")
	if d.m.layoutKind() != layoutColumn || !strings.Contains(d.m.plain(), "┌ 詳細 · キュー  Enter で広げる") {
		t.Fatalf("L で 1 列にならない:\n%s", d.m.plain())
	}
	d.key(t, "L")
	if v := d.m.plain(); d.m.layoutKind() != layoutWide || !strings.Contains(v, "┌ 詳細 · キュー") || strings.Contains(v, "Enter で広げる") {
		t.Fatalf("L でダッシュボードに戻らない:\n%s", d.m.plain())
	}
	if !strings.Contains(helpText, "L          ダッシュボード") {
		t.Error("キー一覧に L が無い")
	}
}

func TestWideAnswersWithoutOpening(t *testing.T) {
	// ダッシュボードは詳細が右に出ているので、今までどおり一覧から回答できる
	d := dashSetup(t, 120, 40)
	d.key(t, "1")
	if got, _, _ := mustStore(t, d.reg).Get(d.item.ID); got.Status != queue.StatusAnswered {
		t.Fatalf("ダッシュボードで回答できない: %q", d.m.status)
	}
}
