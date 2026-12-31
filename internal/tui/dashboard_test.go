package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/inari111/hcq/internal/agents"
	"github.com/inari111/hcq/internal/deliver"
	"github.com/inari111/hcq/internal/hc"
	"github.com/inari111/hcq/internal/overview"
	"github.com/inari111/hcq/internal/plan"
	"github.com/inari111/hcq/internal/queue"
	"github.com/inari111/hcq/internal/request"
)

// recSender は送った文を覚える。err を入れると失敗する
type recSender struct {
	err  error
	sent []string
}

func (r *recSender) Send(_ context.Context, to, msg string) error {
	r.sent = append(r.sent, to+": "+msg)
	return r.err
}

type dash struct {
	m      Model
	reg    *queue.Registry
	src    *overview.Source
	sender *recSender
	reqs   map[string]string // 題 → id
	item   queue.Item
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// dashSetup は acme（キューと依頼）と example（依頼だけ）を置き、プランと偽の hc を用意して、w x h の画面を読み終えた状態にする
func dashSetup(t *testing.T, w, h int) *dash {
	t.Helper()
	return dashSetupWith(t, w, h, false)
}

// dashSetupPlans は dashSetup と同じで、プランの区画も出す（--plans）
func dashSetupPlans(t *testing.T, w, h int) *dash {
	t.Helper()
	return dashSetupWith(t, w, h, true)
}

func dashSetupWith(t *testing.T, w, h int, plans bool) *dash {
	t.Helper()
	t.Setenv("HC_TERMINAL_ID", "") // hc の terminal の中でテストを走らせても、「（この画面）」が付かないように
	root, srcDir := t.TempDir(), t.TempDir()
	for _, d := range []string{"acme/queue", "acme/requests", "example/requests"} {
		os.MkdirAll(filepath.Join(root, d), 0o700)
	}
	reg := &queue.Registry{Root: root}
	st, _ := reg.Store("acme")
	it, err := st.Add(queue.AddInput{Type: "decision", Priority: "P1", Area: "blog", From: "acme", Title: "published_at を移すか",
		Options: []queue.Option{{Key: "A", Label: "そのまま"}, {Key: "B", Label: "移す"}}})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(srcDir, "Acme/blog/plans/20261115-move/move.md"), "# 記事 API の移行\n\n状態: 段階 2 の途中\n\n## TODO\n\n- [x] 段階 1: 新しい表を作る\n- [ ] 段階 2: 両方に書く\n- [ ] 段階 3: 古い表を消す\n")
	writeFile(t, filepath.Join(srcDir, "Acme/blog/plans/20261101-retry/retry.md"), "# 再送の間隔\n\n## TODO\n\n- [x] 段階 1\n")

	sender := &recSender{}
	now := time.Now()
	src := &overview.Source{Queues: reg, Plans: &plan.Scanner{Src: srcDir, Root: root}, Sender: sender, Now: func() time.Time { return now }}
	reqs := map[string]string{}
	rs, _ := src.Requests("acme")
	rs.Now = src.Now // id に作った時刻の分が入るので、途中で時計の分が変わっても example と id がそろうように固定する
	for _, title := range []string{"記事 API の移行", "ログイン不具合の調査"} {
		r, err := rs.Add(request.AddInput{Title: title})
		if err != nil {
			t.Fatal(err)
		}
		reqs[title] = r.ID
	}
	rs.LinkItem(reqs["記事 API の移行"], it.ID)
	// example の依頼は acme の「記事 API の移行」と同じ id になる（id は org ごとの連番）。子は org のラベルでも絞るので混ざらない
	es, _ := src.Requests("example")
	es.Now = src.Now
	if r, err := es.Add(request.AddInput{Title: "example の依頼"}); err != nil || r.ID != reqs["記事 API の移行"] {
		t.Fatalf("example の依頼 %+v err %v（同じ id になる前提）", r, err)
	}
	// 司令塔 acme（t0a）の下に子 2 つ。t0z は素のシェル（既定では隠す）
	fake := &hc.Fake{Terminals: []hc.Terminal{
		{Address: "t0z", Agent: "zsh", Cwd: filepath.Join(srcDir, "Acme"), State: "live"},
		{Address: "t0a", Name: "acme", Agent: "claude-code", Cwd: filepath.Join(srcDir, "Acme"), State: "live", Status: "done", Template: "commander",
			StatusMS: now.Add(-5 * time.Minute).UnixMilli(), Title: "acme の司令塔"},
		{Address: "t1b", Name: "acme-migrate", Agent: "claude-code", Parent: "t0a", State: "live", Status: "working", Template: "worker",
			Labels: map[string]string{"org": "acme", request.LabelKey: reqs["記事 API の移行"]}, Title: "段階 2 の実装", StatusMS: now.Add(-90 * time.Minute).UnixMilli()},
		{Address: "t1d", Name: "acme-forgot", Agent: "claude-code", Parent: "t0a", State: "live", Status: "done", Template: "worker",
			Labels: map[string]string{"org": "acme"}},
	}, Screens: map[string]string{"t0a": "> 依頼を受けた\n\n⏺ 子に渡した\n", "t1b": "テストを走らせている\n"}}
	src.HC = fake
	src.Agents = &agents.Loader{HC: fake, Src: srcDir}

	m := New(&deliver.Service{Queues: reg, Sender: &fakeSender{}}, "").WithSource(src).WithLayout(LayoutAuto).WithPlans(plans)
	m = step(t, m, tea.WindowSizeMsg{Width: w, Height: h})
	d := &dash{m: m, reg: reg, src: src, sender: sender, reqs: reqs, item: it}
	d.reload(t)
	return d
}

// reload はキュー・進行中・プランを読み直して画面に渡す
func (d *dash) reload(t *testing.T) {
	t.Helper()
	d.m = step(t, d.m, d.m.loadList()())
	d.m = step(t, d.m, d.m.loadBoard()())
	if cmd := d.m.loadPlans(); cmd != nil {
		d.m = step(t, d.m, cmd())
	}
	if cmd := d.m.loadAgents(); cmd != nil {
		d.m = step(t, d.m, cmd())
	}
}

func (d *dash) key(t *testing.T, keys ...string) {
	t.Helper()
	for _, k := range keys {
		switch k {
		case "enter":
			d.m = step(t, d.m, enter)
		case "tab":
			d.m = step(t, d.m, tabKey)
		default:
			d.m = step(t, d.m, runes(k))
		}
	}
}

func checkSize(t *testing.T, v string, w, h int) {
	t.Helper()
	if vh := lipgloss.Height(v); vh > h {
		t.Errorf("画面が %d 行ある（%d まで）", vh, h)
	}
	for _, l := range strings.Split(v, "\n") {
		if lw := lipgloss.Width(l); lw > w {
			t.Errorf("幅 %d を超える行（%d 桁）: %q", w, lw, l)
		}
	}
}

// 依頼の id には作った時刻の「分」が入る。準備の途中で時計の分が変わっても id がそろうように、作成時刻は固定した時刻にする
func TestDashSetupUsesFixedClock(t *testing.T) {
	d := dashSetup(t, 120, 40)
	want := d.src.Now()
	for org, n := range map[string]int{"acme": 2, "example": 1} {
		s, err := d.src.Requests(org)
		if err != nil {
			t.Fatal(err)
		}
		rs, err := s.List(true)
		if err != nil {
			t.Fatal(err)
		}
		if len(rs) != n {
			t.Fatalf("%s の依頼が %d 件ある（%d 件の前提）", org, len(rs), n)
		}
		for _, r := range rs {
			if !r.CreatedAt.Equal(want) {
				t.Errorf("%s の依頼「%s」の作成時刻 %v が、固定した時刻 %v と違う", org, r.Title, r.CreatedAt, want)
			}
		}
	}
}

func TestDashboardShowsThreePanes(t *testing.T) {
	// --plans で開いたときの画面（プランの区画も出す）
	d := dashSetupPlans(t, 120, 40)
	v := d.m.plain()
	checkSize(t, v, 120, 40)
	if head := strings.Split(v, "\n")[0]; !strings.HasSuffix(strings.TrimRight(head, " "), "? キー") {
		t.Errorf("ヘッダーが末尾まで収まっていない: %q", head)
	}
	for _, want := range []string{
		"┌ 進行中 3", "┌ キュー  あなたの番 1 · AI 対応中 0", "┌ プラン 1", "┌ 詳細 · キュー",
		"記事 API の移行  あなたの番", "子 acme-migrate  working · 判断待ち 1",
		"ログイン不具合の調査  作業中", "子なし",
		"example の依頼  作業中",
		"依頼に紐づかない子 1: acme-forgot",
		"P1 acme decision    published_at を移すか",
		"blog  記事 API の移行  [#--] 1/3", "次: 段階 2: 両方に書く",
		"進行中 3 · プラン 1",
	} {
		if !strings.Contains(v, want) {
			t.Errorf("画面に %q が無い", want)
		}
	}
	if strings.Contains(v, "再送の間隔") {
		t.Error("終わったプランが既定で出ている")
	}
	// 同じ id の別 org の依頼に、acme の子が混ざらない
	for _, r := range d.m.board.Requests {
		if r.Org == "example" && len(r.Children) != 0 {
			t.Errorf("example の依頼に子が混ざった: %+v", r.Children)
		}
	}
	if t.Failed() {
		t.Log("\n" + v)
	}
}

func TestPaneSwitchAndKeysOnlyInQueue(t *testing.T) {
	d := dashSetupPlans(t, 120, 40)
	d.key(t, "V") // キュー → 進行中
	if d.m.focus != paneRequests || !strings.Contains(d.m.plain(), "┌ 詳細 · 進行中") {
		t.Fatalf("V で進行中に移らない: focus = %v", d.m.focus)
	}
	// 回答のキーは進行中では効かない
	d.key(t, "1", "a", "m")
	got, _, _ := mustStore(t, d.reg).Get(d.item.ID)
	if got.Status != queue.StatusOpen || d.m.mode != modeNormal {
		t.Fatalf("進行中の区画で回答のキーが効いた: status %s mode %v", got.Status, d.m.mode)
	}
	d.key(t, "v", "v") // 進行中 → キュー → プラン
	if d.m.focus != panePlans {
		t.Fatalf("v で プランに移らない: focus = %v", d.m.focus)
	}
	v := d.m.plain()
	for _, want := range []string{"┌ 詳細 · プラン", "TODO 1/3  [#--]", "[x] 段階 1: 新しい表を作る", "段階 2: 両方に書く  ← 次", "状態: 段階 2 の途中", "o md を開く"} {
		if !strings.Contains(v, want) {
			t.Errorf("プランの詳細に %q が無い:\n%s", want, v)
		}
	}
	d.key(t, "v") // プラン → エージェント（回る）
	if d.m.focus != paneAgents {
		t.Fatalf("v が回らない: focus = %v", d.m.focus)
	}
}

func mustStore(t *testing.T, reg *queue.Registry) *queue.Store {
	t.Helper()
	st, err := reg.Store("acme")
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func (d *dash) selectRequest(t *testing.T, title string) {
	t.Helper()
	d.m.focus = paneRequests
	for range 10 {
		if r := d.m.selRequest(); r != nil && r.Title == title {
			return
		}
		d.key(t, "j")
	}
	t.Fatalf("依頼 %q を選べない", title)
}

func TestRequestDetailAndClose(t *testing.T) {
	d := dashSetupPlans(t, 120, 40)
	d.selectRequest(t, "記事 API の移行")
	v := d.m.plain()
	for _, want := range []string{"状態: あなたの番", "acme-migrate  working  段階 2 の実装", "キュー（判断待ち 1）", "published_at を移すか", "x 閉じる（司令塔に知らせる）", "y 子への hc attach をコピー"} {
		if !strings.Contains(v, want) {
			t.Errorf("依頼の詳細に %q が無い:\n%s", want, v)
		}
	}

	// 1 回目の x では閉じない
	d.key(t, "x")
	if len(d.sender.sent) != 0 || !strings.Contains(d.m.status, "もう一度 x") {
		t.Fatalf("1 回目の x で送った / 案内が無い: sent %v status %q", d.sender.sent, d.m.status)
	}
	// 間に別のキーを押すと取り消される
	d.key(t, "J", "x")
	if len(d.sender.sent) != 0 {
		t.Fatalf("x の間に別のキーを押しても閉じた: %v", d.sender.sent)
	}
	d.key(t, "x")
	if len(d.sender.sent) != 1 || !strings.Contains(d.sender.sent[0], "acme: hcq 依頼 "+d.reqs["記事 API の移行"]) || !strings.Contains(d.m.status, "知らせた") {
		t.Fatalf("2 回目の x: sent %v status %q", d.sender.sent, d.m.status)
	}
	rs, _ := d.src.Requests("acme")
	r, _ := rs.Get(d.reqs["記事 API の移行"])
	if r.State != request.StateDone {
		t.Fatalf("閉じていない: %s", r.State)
	}
	// 既定の一覧から消え、tab で「完了」として出る
	d.reload(t)
	if strings.Contains(d.m.plain(), "記事 API の移行  ") && d.m.selRequest() != nil && d.m.selRequest().Title == "記事 API の移行" {
		t.Error("閉じた依頼が既定の一覧に残っている")
	}
	d.key(t, "tab")
	d.reload(t)
	if v := d.m.plain(); !strings.Contains(v, "記事 API の移行  完了") || !strings.Contains(v, "再送の間隔") {
		t.Errorf("tab で完了した依頼と終わったプランが出ない:\n%s", v)
	}
}

func TestCloseUndeliveredAndRedeliver(t *testing.T) {
	d := dashSetup(t, 120, 40)
	d.selectRequest(t, "ログイン不具合の調査")
	d.sender.err = errors.New("exit 3")
	d.key(t, "x", "x")
	if !strings.Contains(d.m.status, "知らせられなかった") {
		t.Fatalf("status = %q", d.m.status)
	}
	d.reload(t)
	d.selectRequest(t, "ログイン不具合の調査")
	v := d.m.plain()
	for _, want := range []string{"ログイン不具合の調査  完了 · 未配達", "d で送り直す", "閉じたことを司令塔に知らせられていない"} {
		if !strings.Contains(v, want) {
			t.Errorf("画面に %q が無い:\n%s", want, v)
		}
	}
	d.sender.err = nil
	d.key(t, "d")
	if !strings.Contains(d.m.status, "送り直した") || len(d.sender.sent) != 2 {
		t.Fatalf("d: status %q sent %v", d.m.status, d.sender.sent)
	}
	// 届いたら既定の一覧から消える
	d.reload(t)
	if strings.Contains(d.m.plain(), "ログイン不具合の調査") {
		t.Errorf("届いた後も既定の一覧に残っている:\n%s", d.m.plain())
	}
}

// ユーザー待ちなのに判断を送れる項目（紐づいた未回答の項目）が無い依頼は、一覧と詳細に印を出す。
// CLI を通らずに waiting になった、すでにある記録にも出す
func TestWaitingWithoutUnansweredItem(t *testing.T) {
	setWaiting := func(d *dash, titles ...string) {
		rs, _ := d.src.Requests("acme")
		for _, title := range titles {
			if _, err := rs.Set(d.reqs[title], request.SetInput{State: request.StateWaiting}); err != nil {
				t.Fatal(err)
			}
		}
		d.reload(t)
	}
	d := dashSetup(t, 120, 40)
	setWaiting(d, "記事 API の移行", "ログイン不具合の調査")
	d.selectRequest(t, "ログイン不具合の調査")
	v := d.m.plain()
	checkSize(t, v, 120, 40)
	for _, want := range []string{"ログイン不具合の調査  未回答なし", "記事 API の移行  あなたの番", "状態: 未回答なし", "判断を送れる未回答の項目"} {
		if !strings.Contains(v, want) {
			t.Errorf("画面に %q が無い:\n%s", want, v)
		}
	}

	// 紐づいた項目に回答すると、もう判断を送れないので印が出る
	if _, err := mustStore(t, d.reg).Answer(d.item.ID, queue.Answer{Action: "choose", Choice: "A", Via: "tui"}); err != nil {
		t.Fatal(err)
	}
	d.reload(t)
	if v := d.m.plain(); !strings.Contains(v, "記事 API の移行  未回答なし") {
		t.Errorf("回答した後に印が出ない:\n%s", v)
	}

	// 狭い画面（タブ）では題が切れるが、一覧の行の印は切れずに残る
	d = dashSetup(t, 80, 24)
	setWaiting(d, "ログイン不具合の調査")
	d.selectRequest(t, "ログイン不具合の調査")
	v = d.m.plain()
	row := ""
	for _, l := range strings.Split(v, "\n") {
		if strings.Contains(l, "acme  ログイン") {
			row = l
		}
	}
	if !strings.Contains(row, "未回答なし") {
		t.Errorf("80x24 の一覧の行に印が無い: %q\n%s", row, v)
	}
}

func TestNoQueueOrg(t *testing.T) {
	d := dashSetup(t, 120, 40)
	d.key(t, "]", "]") // all → acme → example
	d.reload(t)
	if d.m.org != "example" {
		t.Fatalf("org = %q", d.m.org)
	}
	v := d.m.plain()
	for _, want := range []string{"この org はキューを使っていない", "example の依頼"} {
		if !strings.Contains(v, want) {
			t.Errorf("画面に %q が無い:\n%s", want, v)
		}
	}
}

func TestNarrowFallsBackToTabs(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {120, 29}, {60, 20}} {
		w, h := size[0], size[1]
		d := dashSetup(t, w, h)
		v := d.m.plain()
		checkSize(t, v, w, h)
		if strings.Contains(v, "┌ ") {
			t.Errorf("%dx%d: 枠（ダッシュボード）が出ている", w, h)
		}
		if !strings.Contains(v, " エージェント  進行中  キュー ") || strings.Contains(v, " プラン ") {
			t.Errorf("%dx%d: 区画のタブが無い:\n%s", w, h, v)
		}
		d.key(t, "V")
		if v := d.m.plain(); !strings.Contains(v, "依頼 "+d.reqs["記事 API の移行"]) && !strings.Contains(v, "依頼 "+d.reqs["ログイン不具合の調査"]) {
			t.Errorf("%dx%d: V で進行中のタブにならない:\n%s", w, h, v)
		}
		checkSize(t, d.m.plain(), w, h)
	}
}

func TestHCErrorShown(t *testing.T) {
	d := dashSetup(t, 120, 40)
	d.src.HC = &hc.Fake{Err: errors.New("hc が無い")}
	d.reload(t)
	if v := d.m.plain(); !strings.Contains(v, "子 （hc から読めない）") {
		t.Errorf("hc から読めないことが出ていない:\n%s", v)
	}
}

func TestWithoutSourceShowsOnlyQueue(t *testing.T) {
	m, _, _, _ := setup(t, 120, 40)
	v := m.plain()
	if strings.Contains(v, "進行中") || strings.Contains(v, "プラン") {
		t.Errorf("出どころが無いのに進行中やプランが出ている:\n%s", v)
	}
	m = step(t, m, runes("v"))
	if m.focus != paneQueue {
		t.Errorf("区画が 1 つなのに v で動いた: %v", m.focus)
	}
}

func TestWindowEntries(t *testing.T) {
	e := [][]string{{"a1", "a2"}, {"b1", "b2"}, {"c1", "c2"}, {"d"}}
	lines, first, last := windowEntries(e, 2, 4)
	if strings.Join(lines, ",") != "b1,b2,c1,c2" || first != 1 || last != 3 {
		t.Fatalf("lines %v first %d last %d", lines, first, last)
	}
	if got := rangeNote(first, last, len(e)); got != "（2〜3 / 4）" {
		t.Fatalf("rangeNote = %q", got)
	}
	if got := rangeNote(0, 4, 4); got != "" {
		t.Fatalf("全部出しているのに rangeNote = %q", got)
	}
	if got := bar(1, 3); got != "[#--]" {
		t.Fatalf("bar = %q", got)
	}
	if got := bar(7, 20); got != "[###-------]" {
		t.Fatalf("bar(7, 20) = %q", got)
	}
}

func TestLoadingBeforeFirstRead(t *testing.T) {
	d := dashSetup(t, 120, 40)
	m := New(d.m.svc, "").WithSource(d.src).WithLayout(LayoutAuto)
	m = step(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	if v := m.plain(); !strings.Contains(v, "読み込み中…（hc に子の状態を聞いている）") || strings.Contains(v, "進行中の依頼は無い") {
		t.Errorf("読む前に「無い」と出ている:\n%s", v)
	}
}
