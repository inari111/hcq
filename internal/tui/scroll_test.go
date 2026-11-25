package tui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/inari111/hcq/internal/queue"
)

const longTitle = "長い本文の項目"

// longSetup は dashSetup に、本文の長い項目（番号を振った 60 行、全角だけの長い行、空白の無い英字の長い行、最後の行）を足して選ぶ
func longSetup(t *testing.T, w, h int) *dash {
	t.Helper()
	d := dashSetup(t, w, h)
	var b strings.Builder
	for i := 1; i <= 60; i++ {
		fmt.Fprintf(&b, "本文 %02d 行目\n", i)
	}
	b.WriteString(strings.Repeat("全角の長い行", 30) + "\n")
	b.WriteString(strings.Repeat("abcdefghij", 30) + "\n")
	b.WriteString("本文の最後")
	_, err := mustStore(t, d.reg).Add(queue.AddInput{Type: "decision", Priority: "P0", Area: "blog", From: "acme", Title: longTitle,
		Options: []queue.Option{{Key: "A", Label: "そのまま"}, {Key: "B", Label: "移す"}}, Body: b.String()})
	if err != nil {
		t.Fatal(err)
	}
	d.reload(t)
	d.selectItem(t, longTitle)
	return d
}

// selectItem はキューの区画で、題が title の項目を j / k で選ぶ
func (d *dash) selectItem(t *testing.T, title string) {
	t.Helper()
	for range d.m.items {
		d.key(t, "k")
	}
	for range d.m.items {
		if d.m.detail != nil && d.m.detail.Title == title {
			return
		}
		d.key(t, "j")
	}
	t.Fatalf("%q を選べない（選んでいるのは %v）", title, d.m.detail)
}

var namedKeys = map[string]tea.KeyPressMsg{
	"ctrl+d": {Code: 'd', Mod: tea.ModCtrl},
	"ctrl+u": {Code: 'u', Mod: tea.ModCtrl},
	"pgdown": {Code: tea.KeyPgDown},
	"pgup":   {Code: tea.KeyPgUp},
	"down":   {Code: tea.KeyDown},
	"up":     upKey,
	"home":   {Code: tea.KeyHome},
	"end":    {Code: tea.KeyEnd},
	"esc":    escKey,
}

// pressKeys はキーを押す。名前のあるキー（ctrl+d や pgdown）も押せる
func (d *dash) pressKeys(t *testing.T, keys ...string) {
	t.Helper()
	for _, k := range keys {
		if msg, ok := namedKeys[k]; ok {
			d.m = step(t, d.m, msg)
			continue
		}
		d.key(t, k)
	}
}

// first は詳細で出している最初の行の位置
func (d *dash) first() int {
	f, _, _ := d.m.detailRange()
	return f
}

// atEnd は詳細の最後の行まで出しているかを返す
func (d *dash) atEnd() bool {
	_, last, total := d.m.detailRange()
	return last == total
}

func TestDetailScrollInColumn(t *testing.T) {
	const w, h = 90, 50
	d := longSetup(t, w, h)
	if !d.m.columnDetailShown() {
		t.Fatal("詳細つきの 1 列になっていない")
	}
	v := d.m.plain()
	if !strings.Contains(v, longTitle) || strings.Contains(v, "本文の最後") {
		t.Fatalf("先頭から出ていない、または全部が収まっている:\n%s", v)
	}
	if !strings.Contains(v, "┌ 詳細 · キュー（1〜") || !strings.Contains(v, "J / K で上下）  Enter で広げる") {
		t.Fatalf("詳細の見出しに位置と動かすキーが無い:\n%s", v)
	}

	// J で下げていけば末尾（本文の後ろのキーの案内）まで出る。途中のどの画面も幅と高さを超えない（全角の長い行も折り返す）
	for i := 0; !d.atEnd(); i++ {
		if i > 100 {
			t.Fatal("J で末尾まで下げられない")
		}
		checkSize(t, d.m.plain(), w, h)
		d.pressKeys(t, "J")
	}
	if v := d.m.plain(); !strings.Contains(v, "本文の最後") || !strings.Contains(v, "1〜9 選ぶ") || !strings.Contains(v, "全角の長い行全角の長い行") {
		t.Errorf("末尾まで下げても、本文の最後か全角の長い行かキーの案内が出ていない:\n%s", v)
	}

	// 末尾より下には動かないので、K 1 回ですぐ上に戻る
	end := d.first()
	d.pressKeys(t, "J", "J")
	if d.first() != end || d.m.scroll != end {
		t.Fatalf("末尾を越えて下がった: first %d scroll %d（末尾は %d）", d.first(), d.m.scroll, end)
	}
	d.pressKeys(t, "K")
	if d.first() != end-5 {
		t.Fatalf("K で 5 行戻らない: %d → %d", end, d.first())
	}

	// 読み直し（2 秒ごと）では位置を変えない
	at := d.first()
	d.reload(t)
	if d.first() != at {
		t.Fatalf("読み直しで位置が変わった: %d → %d", at, d.first())
	}

	// 項目を変えたら先頭に戻る。ふだんの画面の j / k は一覧を動かす
	d.pressKeys(t, "j")
	if d.m.detail == nil || d.m.detail.Title == longTitle || d.m.scroll != 0 {
		t.Fatalf("j で次の項目に移って先頭に戻らない: %v scroll %d", d.m.detail, d.m.scroll)
	}
	d.pressKeys(t, "k")
	if d.m.detail == nil || d.m.detail.Title != longTitle || d.first() != 0 {
		t.Fatalf("k で戻った項目が先頭から出ない: first %d", d.first())
	}
	if v := d.m.plain(); !strings.Contains(v, "本文 01 行目") {
		t.Fatalf("先頭の行が出ていない:\n%s", v)
	}
}

func TestDetailScrollWhileOpen(t *testing.T) {
	const w, h = 90, 50
	d := longSetup(t, w, h)
	// 下の区画で下げた位置のまま広げる
	d.pressKeys(t, "J", "J", "enter")
	if !d.m.detailOpen() || d.first() != 10 {
		t.Fatalf("Enter で、下の区画で読んでいた位置のまま広がらない: open %v first %d", d.m.open, d.first())
	}
	d.pressKeys(t, "g")
	if !d.m.detailOpen() {
		t.Fatal("Enter で詳細が広がらない")
	}
	if v := d.m.plain(); !strings.Contains(v, "┌ 詳細 · キュー（1〜") || !strings.Contains(v, "Esc で一覧 · j / k で上下") {
		t.Fatalf("広げた詳細の見出しに位置と動かすキーが無い:\n%s", v)
	}
	sel := d.m.selKey()

	steps := []struct {
		key  string
		want func(before int) int
	}{
		{"j", func(b int) int { return b + 1 }},
		{"down", func(b int) int { return b + 1 }},
		{"k", func(b int) int { return b - 1 }},
		{"up", func(b int) int { return b - 1 }},
		{"pgdown", func(b int) int { return b + d.m.halfPage() }},
		{"ctrl+d", func(b int) int { return b + d.m.halfPage() }},
		{"pgup", func(b int) int { return b - d.m.halfPage() }},
		{"ctrl+u", func(b int) int { return b - d.m.halfPage() }},
		{"J", func(b int) int { return b + 5 }},
		{"K", func(b int) int { return b - 5 }},
	}
	// 末尾より下と先頭より上には動かない
	_, dh, _ := d.m.detailSize()
	_, _, total := d.m.detailRange()
	clamp := func(v int) int { return max(0, min(v, total-dh)) }
	for _, s := range steps {
		before := d.first()
		d.pressKeys(t, s.key)
		if got, want := d.first(), clamp(s.want(before)); got != want {
			t.Errorf("%s: 先頭の行 %d → %d, want %d", s.key, before, got, want)
		}
		if d.m.selKey() != sel || !d.m.open {
			t.Fatalf("%s で項目が変わったか、詳細が閉じた", s.key)
		}
	}

	d.pressKeys(t, "G")
	if v := d.m.plain(); !d.atEnd() || !strings.Contains(v, "本文の最後") {
		t.Fatalf("G で末尾に行かない:\n%s", v)
	}
	checkSize(t, d.m.plain(), w, h)
	d.pressKeys(t, "g")
	if v := d.m.plain(); d.first() != 0 || !strings.Contains(v, longTitle) {
		t.Fatalf("g で先頭に戻らない:\n%s", v)
	}
	d.pressKeys(t, "end")
	if !d.atEnd() {
		t.Fatal("End で末尾に行かない")
	}
	d.pressKeys(t, "home")
	if d.first() != 0 {
		t.Fatal("Home で先頭に戻らない")
	}

	// Esc で一覧に戻ると、j / k は一覧を動かし、詳細は先頭から出る
	d.pressKeys(t, "G", "esc", "j")
	if d.m.open || d.m.selKey() == sel || d.m.scroll != 0 {
		t.Fatalf("Esc の後の j で次の項目に移らない: open %v scroll %d", d.m.open, d.m.scroll)
	}
}

func TestDetailScrollInWideAndTabs(t *testing.T) {
	for _, c := range []struct {
		w, h int
		kind layoutKind
	}{{120, 40, layoutWide}, {80, 24, layoutTabs}} {
		d := longSetup(t, c.w, c.h)
		if d.m.layoutKind() != c.kind {
			t.Fatalf("%dx%d: 並べ方が %v", c.w, c.h, d.m.layoutKind())
		}
		v := d.m.plain()
		if strings.Contains(v, "本文の最後") || !strings.Contains(v, "1〜") || !strings.Contains(v, "J / K で上下") {
			t.Fatalf("%dx%d: 位置の知らせが無いか、全部が収まっている:\n%s", c.w, c.h, v)
		}
		for i := 0; !d.atEnd(); i++ {
			if i > 100 {
				t.Fatalf("%dx%d: J で末尾まで下げられない", c.w, c.h)
			}
			checkSize(t, d.m.plain(), c.w, c.h)
			d.pressKeys(t, "J")
		}
		if v := d.m.plain(); !strings.Contains(v, "本文の最後") || !strings.Contains(v, "1〜9 選ぶ") {
			t.Fatalf("%dx%d: 末尾まで下げても最後の行が出ていない:\n%s", c.w, c.h, v)
		}
		// 広げた画面ではないので、j / k / g / G は詳細を動かさない
		before := d.m.scroll
		d.pressKeys(t, "g")
		if d.m.scroll != before {
			t.Fatalf("%dx%d: 広げていないのに g で詳細が動いた", c.w, c.h)
		}
	}
}

func TestScrollKeysDoNotAnswer(t *testing.T) {
	// 詳細を動かすキーは、どの画面で押しても回答・入力・区画の移動にならない
	d := longSetup(t, 90, 50)
	id := d.m.selID
	all := []string{"J", "K", "ctrl+d", "ctrl+u", "pgdown", "pgup"}
	open := append([]string{"j", "k", "down", "up", "g", "G", "home", "end"}, all...)
	d.pressKeys(t, all...)
	d.pressKeys(t, "enter")
	d.pressKeys(t, open...)
	got, _, err := mustStore(t, d.reg).Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != queue.StatusOpen || d.m.mode != modeNormal || len(d.m.drafts) != 0 || d.m.focus != paneQueue || d.m.selID != id {
		t.Fatalf("詳細を動かすキーで状態が変わった: status %s mode %d drafts %v focus %v sel %s", got.Status, d.m.mode, d.m.drafts, d.m.focus, d.m.selID)
	}
	for _, k := range open {
		if answerKey(k) {
			t.Errorf("%s は回答のキーとぶつかる", k)
		}
	}
	for _, want := range []string{"J / K", "g / G", "PgDn"} {
		if !strings.Contains(helpText, want) {
			t.Errorf("キー一覧に %q が無い", want)
		}
	}
}

// selected は選んでいる区画で選んでいるものの key
func (d *dash) selected() string {
	switch d.m.focus {
	case paneAgents:
		return d.m.selAgent
	case paneRequests:
		return d.m.selReq
	case panePlans:
		return d.m.selPlan
	}
	return d.m.selKey()
}

func TestDetailOpenNextPrev(t *testing.T) {
	// 広げた詳細では n / p で前後の項目に移り、詳細は先頭から出る。4 区画とも同じ
	for _, c := range []struct {
		name string
		keys []string // キューから区画に移るキー
		pane pane
	}{
		{"キュー", nil, paneQueue},
		{"進行中", []string{"V"}, paneRequests},
		{"エージェント", []string{"V", "V"}, paneAgents},
		{"プラン", []string{"v"}, panePlans},
	} {
		d := longSetup(t, 90, 50)
		if c.pane == panePlans {
			// 移る先が要るので、終わっていないプランをもう 1 つ足す
			d = dashSetupPlans(t, 90, 50)
			writeFile(t, filepath.Join(d.src.Plans.Src, "Acme/blog/plans/20261120-index/index.md"), "# 索引を足す\n\n## TODO\n\n- [ ] 段階 1\n")
			d.reload(t)
		}
		d.pressKeys(t, c.keys...)
		if d.m.focus != c.pane {
			t.Fatalf("%s: 区画に移れない: %v", c.name, d.m.focus)
		}
		d.pressKeys(t, "k", "k", "k", "k") // 先頭の項目から始める
		first := d.selected()

		// ふだんの画面では n / p は効かない
		d.pressKeys(t, "n")
		if d.selected() != first {
			t.Fatalf("%s: 広げていないのに n で項目が移った", c.name)
		}

		d.pressKeys(t, "enter")
		d.m.scroll = 3 // 詳細を下げてある
		d.pressKeys(t, "n")
		second := d.selected()
		if second == first || !d.m.detailOpen() || d.m.scroll != 0 {
			t.Fatalf("%s: n で次の項目に移って先頭から出ない: sel %s → %s open %v scroll %d", c.name, first, second, d.m.detailOpen(), d.m.scroll)
		}
		if v := d.m.plain(); !strings.Contains(v, "┌ 詳細 · "+c.name) || !strings.Contains(v, "n / p で前後") {
			t.Fatalf("%s: n の後の画面が広げた詳細でないか、見出しに n / p の案内が無い:\n%s", c.name, v)
		}
		d.m.scroll = 3
		d.pressKeys(t, "p")
		if d.selected() != first || !d.m.detailOpen() || d.m.scroll != 0 {
			t.Fatalf("%s: p で前の項目に戻って先頭から出ない: sel %s open %v scroll %d", c.name, d.selected(), d.m.detailOpen(), d.m.scroll)
		}
	}
	if !strings.Contains(helpText, "n / p") {
		t.Error("キー一覧に n / p が無い")
	}
}
