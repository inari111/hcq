package tui

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/inari111/hcq/internal/hc"
	"github.com/inari111/hcq/internal/queue"
)

func fastScreen(t *testing.T) {
	t.Helper()
	orig := screenDelay
	screenDelay = time.Millisecond
	t.Cleanup(func() { screenDelay = orig })
}

// focusAgents はキューから V を 2 回押して、エージェントの区画に移る
func (d *dash) focusAgents(t *testing.T) {
	t.Helper()
	d.key(t, "V", "V")
	if d.m.focus != paneAgents {
		t.Fatalf("V V でエージェントに移らない: focus = %v", d.m.focus)
	}
}

// screen は選んでいる行の画面（hc read）を読んで渡す
func (d *dash) screen(t *testing.T) {
	t.Helper()
	d.m = step(t, d.m, d.m.loadScreen()())
}

func (d *dash) selectAgent(t *testing.T, label string) {
	t.Helper()
	for range 10 {
		if n := d.m.selAgentNode(); n != nil && n.Label() == label {
			return
		}
		d.key(t, "j")
	}
	t.Fatalf("エージェント %q が見つからない", label)
}

func (d *dash) fake() *hc.Fake { return d.src.HC.(*hc.Fake) }

func TestAgentsPaneInWide(t *testing.T) {
	d := dashSetup(t, 120, 40)
	v := d.m.plain()
	checkSize(t, v, 120, 40)
	for _, want := range []string{
		"┌ エージェント 3  working 1 · シェル 1 隠し",
		" acme  done 5 分前  acme の司令塔",
		"   acme-migrate  working 1 時間前  段階 2 の実装",
		"   acme-forgot  done",
		"┌ 進行中 3", "┌ キュー  あなたの番 1",
	} {
		if !strings.Contains(v, want) {
			t.Errorf("画面に %q が無い", want)
		}
	}
	// 区画の並びは エージェント・進行中・キュー。プランは既定では出さない（--plans のときだけ）
	if strings.Contains(v, "┌ プラン") {
		t.Error("プランの区画が既定で出ている")
	}
	order := []string{"┌ エージェント", "┌ 進行中", "┌ キュー"}
	last := -1
	for _, o := range order {
		i := strings.Index(v, o)
		if i < last {
			t.Errorf("%q の位置が並びと違う", o)
		}
		last = i
	}
	if strings.Contains(v, "t0z") {
		t.Error("素のシェルが既定で出ている")
	}
	if t.Failed() {
		t.Log("\n" + v)
	}
}

func TestAgentsDetailAndScreen(t *testing.T) {
	fastScreen(t)
	d := dashSetup(t, 120, 40)
	d.focusAgents(t)
	if d.m.selAgent != "t0a" {
		t.Fatalf("最初の行が選ばれていない: %q", d.m.selAgent)
	}
	if v := d.m.plain(); !strings.Contains(v, "┌ 詳細 · エージェント") || !strings.Contains(v, "読み込み中…") {
		t.Errorf("hc read を読む前の詳細:\n%s", v)
	}
	d.screen(t)
	v := d.m.plain()
	for _, want := range []string{"acme", "t0a · commander · claude-code", "acme の司令塔", "状態: done", "5 分前）", "子: 2", "cwd: ", "画面の末尾", "> 依頼を受けた", "⏺ 子に渡した", "t 入る（hc attach。ctrl+\\ で戻る）"} {
		if !strings.Contains(v, want) {
			t.Errorf("詳細に %q が無い", want)
		}
	}
	// j で選び直すと、詳細と画面がその行のものになる。古い行の画面は出さない
	d.key(t, "j")
	if d.m.selAgent != "t1b" {
		t.Fatalf("j で次に移らない: %q", d.m.selAgent)
	}
	v = d.m.plain()
	for _, want := range []string{"acme-migrate", "親: acme（t0a）", "labels: hcq.req=", "org=acme"} {
		if !strings.Contains(v, want) {
			t.Errorf("t1b の詳細に %q が無い", want)
		}
	}
	if strings.Contains(v, "子に渡した") {
		t.Error("前の行の画面が残っている")
	}
	// 選び直す前に頼んだ画面は捨てる
	d.m = step(t, d.m, screenMsg{address: "t0a", lines: []string{"古い画面"}})
	if strings.Contains(d.m.plain(), "古い画面") {
		t.Error("選び直す前の画面を出した")
	}
	d.screen(t)
	if v := d.m.plain(); !strings.Contains(v, "テストを走らせている") {
		t.Errorf("t1b の画面が出ない:\n%s", v)
	}
	// 待っている間に選び直したら、古い screenTickMsg では読まない
	seq := d.m.screenSeq
	d.key(t, "j")
	if _, cmd := d.m.Update(screenTickMsg{seq}); cmd != nil {
		t.Error("古い screenTickMsg で hc read を呼んだ")
	}
	if _, cmd := d.m.Update(screenTickMsg{d.m.screenSeq}); cmd == nil {
		t.Error("今の screenTickMsg で hc read を呼ばない")
	}
	if t.Failed() {
		t.Log("\n" + d.m.plain())
	}
}

func TestAgentsShellToggle(t *testing.T) {
	d := dashSetup(t, 120, 40)
	d.focusAgents(t)
	d.key(t, ".")
	if !d.m.shells {
		t.Fatal(". でシェルを出す設定にならない")
	}
	v := d.m.plain()
	if !strings.Contains(v, " t0z  シェル") || !strings.Contains(v, "エージェント 4  working 1 · シェルも表示") {
		t.Errorf(". の後にシェルが出ない:\n%s", v)
	}
	d.key(t, ".")
	if v := d.m.plain(); strings.Contains(v, "t0z") || !strings.Contains(v, "シェル 1 隠し") {
		t.Errorf(". をもう一度押してもシェルが隠れない:\n%s", v)
	}
	// 切り替える前に読み始めた結果は捨てる
	stale := agentsMsg{org: "", shells: true}
	before := len(d.m.agents.Nodes)
	d.m = step(t, d.m, stale)
	if len(d.m.agents.Nodes) != before {
		t.Error("シェルの表示を切り替える前の結果を使った")
	}
}

func TestAgentsAttach(t *testing.T) {
	d := dashSetup(t, 120, 40)
	var got []string
	orig := attachCommand
	attachCommand = func(addr string) tea.Cmd {
		got = append(got, addr)
		return func() tea.Msg { return attachDoneMsg{address: addr} }
	}
	t.Cleanup(func() { attachCommand = orig })
	d.focusAgents(t)
	d.selectAgent(t, "acme-migrate")
	d.key(t, "t")
	// 名前ではなく address で入る
	if len(got) != 1 || got[0] != "t1b" {
		t.Fatalf("hc attach の相手 = %v", got)
	}
	d.m = step(t, d.m, attachDoneMsg{address: "t1b"})
	if !strings.Contains(d.m.status, "hc attach t1b から戻った") {
		t.Errorf("戻った後の状態行 = %q", d.m.status)
	}
	d.m = step(t, d.m, attachDoneMsg{address: "t1b", err: errors.New("exit status 1")})
	if !strings.Contains(d.m.status, "失敗した: exit status 1") {
		t.Errorf("失敗した後の状態行 = %q", d.m.status)
	}
	// hcq 自身が動いている terminal には入らない
	d.m.self = "t1b"
	d.key(t, "t")
	if len(got) != 1 || !strings.Contains(d.m.status, "入らない") {
		t.Errorf("自分の terminal に入ろうとした: %v %q", got, d.m.status)
	}
	if v := d.m.plain(); !strings.Contains(v, "acme-migrate  working 1 時間前 （この画面）") {
		t.Errorf("自分の terminal に印が無い:\n%s", v)
	}
	// y は address の hc attach をコピーする
	c := copied(t)
	d.key(t, "y")
	if len(*c) != 1 || (*c)[0] != "hc attach t1b" {
		t.Errorf("コピー = %v", *c)
	}
	// キューの区画では t は効かない
	d.m.self = ""
	d.key(t, "v", "v")
	d.key(t, "t")
	if len(got) != 1 {
		t.Errorf("キューの区画で t が効いた: %v", got)
	}
}

func TestAgentsFollowOrg(t *testing.T) {
	d := dashSetup(t, 120, 40)
	d.key(t, "]") // all → acme
	d.reload(t)
	v := d.m.plain()
	if !strings.Contains(v, "┌ エージェント 3") || !strings.Contains(v, "acme-migrate") {
		t.Errorf("acme でエージェントが出ない:\n%s", v)
	}
	d.key(t, "]") // acme → example
	d.reload(t)
	v = d.m.plain()
	if !strings.Contains(v, "┌ エージェント 0") || !strings.Contains(v, "エージェントはいない") || strings.Contains(v, "acme-migrate") {
		t.Errorf("example に acme のエージェントが出た:\n%s", v)
	}
	// org を切り替える前に読み始めた結果は捨てる
	d.m = step(t, d.m, agentsMsg{org: "acme", snap: d.m.agents})
	if strings.Contains(d.m.plain(), "acme-migrate") {
		t.Error("切り替える前の org の結果を使った")
	}
}

func TestAgentsHCError(t *testing.T) {
	d := dashSetup(t, 120, 40)
	d.fake().Err = errors.New("exec: \"hc\": executable file not found in $PATH")
	d.reload(t)
	v := d.m.plain()
	// 前回の一覧を残し、エラーを 1 行出す
	if !strings.Contains(v, "hc から読めない（前回の一覧）: exec") || !strings.Contains(v, "acme-migrate") {
		t.Errorf("hc が失敗したときの区画:\n%s", v)
	}
	checkSize(t, v, 120, 40)

	// 一度も読めていなければ、空の一覧ではなくエラーを出す
	m := New(d.m.svc, "").WithSource(d.src).WithLayout(LayoutAuto)
	m = step(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	if v := m.plain(); !strings.Contains(v, "読み込み中…（hc ls を読んでいる）") {
		t.Errorf("読む前の区画:\n%s", v)
	}
	m = step(t, m, m.loadAgents()())
	v = m.plain()
	if !strings.Contains(v, "hc から読めない: exec") || strings.Contains(v, "エージェントはいない") {
		t.Errorf("一度も読めていないときの区画:\n%s", v)
	}
	// 1 列でも、エラーの区画を見出しだけに畳まない
	m.layout = LayoutColumn
	m = step(t, m, tea.WindowSizeMsg{Width: 90, Height: 40})
	if v := m.plain(); !strings.Contains(v, "hc から読めない: exec") {
		t.Errorf("1 列でエラーが畳まれた:\n%s", v)
	}

	// 読めるようになったらエラーは消える
	d.fake().Err = nil
	d.reload(t)
	if v := d.m.plain(); strings.Contains(v, "hc から読めない") {
		t.Errorf("読めるようになってもエラーが残る:\n%s", v)
	}
}

func TestAgentsInColumn(t *testing.T) {
	for _, size := range [][2]int{{90, 50}, {60, 50}, {90, 34}, {99, 30}, {60, 26}} {
		w, h := size[0], size[1]
		d := dashSetup(t, w, h)
		d.m.layout = LayoutColumn
		v := d.m.plain()
		checkSize(t, v, w, h)
		// キューを選んでいても、エージェント 3 行がすべて見える
		for _, want := range []string{"┌ エージェント 3", " acme  done", "   acme-migrate  working", "   acme-forgot  done", "┌ 進行中 3", "┌ キュー"} {
			if !strings.Contains(v, want) {
				t.Errorf("%dx%d: 画面に %q が無い:\n%s", w, h, want, v)
			}
		}
		if strings.Contains(v, "エージェント 3（") {
			t.Errorf("%dx%d: エージェントの一部しか出ていない:\n%s", w, h, v)
		}
	}
}

func TestAgentsColumnManyRows(t *testing.T) {
	// エージェントが多くても、キューを選んでいるときにエージェントへ 6 行以上回す
	d := dashSetup(t, 90, 40)
	d.m.layout = LayoutColumn
	f := d.fake()
	for i := range 12 {
		f.Terminals = append(f.Terminals, hc.Terminal{Address: "t9" + string(rune('a'+i)), Name: "acme-w" + string(rune('a'+i)), Agent: "claude-code", Parent: "t0a", State: "live", Status: "working"})
	}
	d.reload(t)
	v := d.m.plain()
	checkSize(t, v, 90, 40)
	parts := d.m.stackParts(90, 20, paneQueue, true)
	if parts[paneAgents].rows < 6 {
		t.Errorf("エージェントの行数 = %d", parts[paneAgents].rows)
	}
	if !strings.Contains(v, "┌ エージェント 15  working 13") || !strings.Contains(v, "（1〜") {
		t.Errorf("エージェントの見出しか範囲が無い:\n%s", v)
	}
	// エージェントを選ぶと、一覧の多くを回す
	d.key(t, "V", "V")
	parts = d.m.stackParts(90, 30, paneAgents, true)
	if parts[paneAgents].rows < 15 {
		t.Errorf("選んだエージェントの行数 = %d", parts[paneAgents].rows)
	}
}

func TestAgentsInTabs(t *testing.T) {
	fastScreen(t)
	d := dashSetup(t, 80, 24)
	if d.m.layoutKind() != layoutTabs {
		t.Fatalf("80x24 がタブでない: %v", d.m.layoutKind())
	}
	if v := d.m.plain(); !strings.Contains(v, " エージェント ") {
		t.Errorf("タブにエージェントが無い:\n%s", v)
	}
	d.focusAgents(t)
	d.screen(t)
	v := d.m.plain()
	checkSize(t, v, 80, 24)
	for _, want := range []string{" acme  done", "acme-migrate", "t0a · commander", "⏺ 子に渡した"} {
		if !strings.Contains(v, want) {
			t.Errorf("タブのエージェントに %q が無い:\n%s", want, v)
		}
	}
}

func TestWithoutAgentsLoader(t *testing.T) {
	// Source に Agents が無ければ、区画は進行中とキュー（プランは --plans のときだけ）
	d := dashSetup(t, 120, 40)
	d.src.Agents = nil
	m := New(d.m.svc, "").WithSource(d.src).WithLayout(LayoutAuto)
	if ps := m.panes(); len(ps) != 2 || ps[0] != paneRequests || ps[1] != paneQueue {
		t.Errorf("panes = %v", ps)
	}
	if m.loadAgents() != nil {
		t.Error("Agents が無いのに読もうとした")
	}
}

func TestHelpHasAgentKeys(t *testing.T) {
	for _, want := range []string{"エージェント → 進行中 → キュー。--plans で開いたときはプランも", "t          選んだ terminal に入る", "o          選んだ terminal を herdr の新しいタブで開く", ".          素のシェル"} {
		if !strings.Contains(helpText, want) {
			t.Errorf("キー一覧に %q が無い", want)
		}
	}
}

func TestAgentsKeepRowsWithLongQueue(t *testing.T) {
	// キューが長く、キューを選んでいても（起動したときの状態）、エージェントに 6 行以上を回す
	for _, c := range []struct {
		layout string
		w, h   int
	}{{LayoutColumn, 90, 50}, {LayoutWide, 120, 40}, {LayoutColumn, 60, 40}} {
		d := dashSetup(t, c.w, c.h)
		d.m.layout = c.layout
		st := mustStore(t, d.reg)
		for i := range 20 {
			if _, err := st.Add(queue.AddInput{Type: "fyi", Priority: "P3", Area: "x", From: "acme", Title: fmt.Sprintf("知らせ %d", i)}); err != nil {
				t.Fatal(err)
			}
		}
		f := d.fake()
		for i := range 5 {
			f.Terminals = append(f.Terminals, hc.Terminal{Address: fmt.Sprintf("t9%d", i), Name: fmt.Sprintf("acme-w%d", i), Agent: "claude-code", Parent: "t0a", State: "live", Status: "working"})
		}
		d.reload(t)
		if d.m.focus != paneQueue {
			t.Fatalf("キューを選んでいない: %v", d.m.focus)
		}
		v := d.m.plain()
		checkSize(t, v, c.w, c.h)
		shown := 0
		for _, n := range d.m.agents.Nodes {
			if strings.Contains(v, " "+n.Label()+"  ") {
				shown++
			}
		}
		if shown < 6 {
			t.Errorf("%s %dx%d: エージェントが %d 行しか見えない:\n%s", c.layout, c.w, c.h, shown, v)
		}
		if !strings.Contains(v, "知らせ") {
			t.Errorf("%s %dx%d: キューが見えない", c.layout, c.w, c.h)
		}
	}
}

func TestAgentsShareOfStack(t *testing.T) {
	// キューを選んでいるとき、キューが長くても短くても、エージェントに並べる高さの 3 分の 1 ほどを回し、キューは半分ほどにとどめる
	for _, c := range []struct {
		name   string
		nq, na int
	}{{"キューが長い", 20, 12}, {"キューが短い", 2, 5}} {
		d := dashSetup(t, 120, 40)
		st := mustStore(t, d.reg)
		for i := range c.nq {
			if _, err := st.Add(queue.AddInput{Type: "fyi", Priority: "P3", Area: "x", From: "acme", Title: fmt.Sprintf("知らせ %d", i)}); err != nil {
				t.Fatal(err)
			}
		}
		f := d.fake()
		for i := range c.na {
			f.Terminals = append(f.Terminals, hc.Terminal{Address: fmt.Sprintf("t9%d", i), Name: fmt.Sprintf("acme-w%d", i), Agent: "claude-code", Parent: "t0a", State: "live", Status: "working"})
		}
		d.reload(t)
		if d.m.focus != paneQueue {
			t.Fatalf("キューを選んでいない: %v", d.m.focus)
		}
		const h = 38
		parts := d.m.stackParts(54, h, paneQueue, false)
		agents, queue := parts[paneAgents].rows+2, parts[paneQueue].rows+2
		if agents < h/3 {
			t.Errorf("%s: エージェントの区画 = %d 行（%d 行のうち）", c.name, agents, h)
		}
		if queue > h/2 {
			t.Errorf("%s: キューの区画 = %d 行（%d 行のうち）", c.name, queue, h)
		}
		v := d.m.plain()
		checkSize(t, v, 120, 40)
		if !strings.Contains(v, "published_at を移すか") {
			t.Errorf("%s: キューが見えない:\n%s", c.name, v)
		}
	}
}

// addFinished は acme の司令塔（t0a）の下に、終わった worker を 1 つ足す（hc ls --all のときだけ出る）
func (d *dash) addFinished() {
	f := d.fake()
	f.Terminals = append(f.Terminals, hc.Terminal{Address: "t1f", Name: "acme-finished", Agent: "sh", Parent: "t0a", State: "finished", Template: "worker",
		Status: "working", Labels: map[string]string{"org": "acme"}})
}

func TestAgentsTabShowsFinished(t *testing.T) {
	// tab はキュー（回答済み・後回し）と同じく、エージェントでも「すべて表示」を切り替える。終わった terminal も出す
	d := dashSetup(t, 120, 40)
	d.addFinished()
	d.reload(t)
	d.focusAgents(t)
	if v := d.m.plain(); strings.Contains(v, "acme-finished") || strings.Contains(v, "終了") {
		t.Errorf("既定で終わった terminal が出た:\n%s", v)
	}
	d.key(t, "tab")
	d.reload(t)
	v := d.m.plain()
	checkSize(t, v, 120, 40)
	// 終わった terminal は親の下に字下げして「終了」と出す。見出しの working には数えない
	for _, want := range []string{"   acme-finished  終了", "┌ エージェント 4  working 1 · シェル 1 隠し", "すべて表示"} {
		if !strings.Contains(v, want) {
			t.Errorf("tab の後に %q が無い:\n%s", want, v)
		}
	}
	// 見出しは狭いと切れるので、見出しの文字列そのものを見る
	if got, want := d.m.agentsTitle(), "エージェント 4  working 1 · シェル 1 隠し · 終了 1"; got != want {
		t.Errorf("見出し = %q, want %q", got, want)
	}
	// 終わった terminal には入らない。詳細にも t と y の案内を出さない
	var got []string
	orig := attachCommand
	attachCommand = func(addr string) tea.Cmd {
		got = append(got, addr)
		return nil
	}
	t.Cleanup(func() { attachCommand = orig })
	d.selectAgent(t, "acme-finished")
	d.key(t, "t", "y")
	if len(got) != 0 || !strings.Contains(d.m.status, "終わった terminal なので入れない") {
		t.Errorf("終わった terminal に入ろうとした: %v %q", got, d.m.status)
	}
	if v := d.m.plain(); strings.Contains(v, "t 入る") || !strings.Contains(v, "状態: 終了") {
		t.Errorf("終わった terminal の詳細:\n%s", v)
	}
	// tab の前に読み始めた結果（終わった terminal を出さない）は捨てる
	stale := agentsMsg{org: "", all: false}
	d.m = step(t, d.m, stale)
	if !strings.Contains(d.m.plain(), "acme-finished") {
		t.Error("tab を押す前の結果を使った")
	}
	// もう一度 tab で隠れ、選択は先頭に戻る
	d.key(t, "tab")
	d.reload(t)
	if v := d.m.plain(); strings.Contains(v, "acme-finished  終了") || strings.Contains(d.m.agentsTitle(), "終了") {
		t.Errorf("tab をもう一度押しても終わった terminal が隠れない:\n%s", v)
	}
	if d.m.selAgent != "t0a" {
		t.Errorf("隠れた行を選んだまま: %q", d.m.selAgent)
	}
}

func TestAgentsTabFromQueue(t *testing.T) {
	// キューを選んだまま tab を押しても、エージェントの区画は終わった terminal を出す（tab はどの区画でも効く）
	d := dashSetup(t, 120, 40)
	d.addFinished()
	d.key(t, "tab")
	d.reload(t)
	if d.m.focus != paneQueue {
		t.Fatalf("キューを選んでいない: %v", d.m.focus)
	}
	if v := d.m.plain(); !strings.Contains(v, "acme-finished  終了") {
		t.Errorf("キューで tab を押した後に、エージェントに終わった terminal が出ない:\n%s", v)
	}
}

func TestAgentsOrgExcludesOtherCommanders(t *testing.T) {
	// 実物の myorg と review のように、ほかの org の司令塔とその子が同じディレクトリ（cwd）で動いていても、
	// org を切り替えたらその org の木だけを出す。example- で始まる名前は、label が無く cwd が Acme の下でも example のもの
	d := dashSetup(t, 120, 40)
	f := d.fake()
	acmeDir := f.Terminals[1].Cwd // t0a（acme の司令塔）の cwd
	f.Terminals = append(f.Terminals,
		hc.Terminal{Address: "t2r", Name: "review", Agent: "claude-code", Cwd: acmeDir, State: "live", Status: "done", Template: "commander"},
		hc.Terminal{Address: "t2s", Name: "review-pr", Agent: "claude-code", Cwd: acmeDir, Parent: "t2r", State: "live", Status: "working", Template: "worker", Labels: map[string]string{"org": "review"}},
		hc.Terminal{Address: "t2e", Name: "example-w", Agent: "claude-code", Cwd: acmeDir, State: "live", Status: "working", Template: "worker"},
	)
	d.key(t, "]") // all → acme
	d.reload(t)
	v := d.m.plain()
	for _, want := range []string{"┌ エージェント 3", " acme  done", "acme-migrate", "acme-forgot"} {
		if !strings.Contains(v, want) {
			t.Errorf("acme に %q が無い:\n%s", want, v)
		}
	}
	// ヘッダーには review のタブが出る（live な司令塔の org）ので、エージェントの行（名前と状態）で確かめる
	for _, bad := range []string{" review  done", "review-pr", "example-w"} {
		if strings.Contains(v, bad) {
			t.Errorf("acme にほかの org の %q が出た:\n%s", bad, v)
		}
	}
	d.key(t, "]") // acme → example
	d.reload(t)
	if v := d.m.plain(); !strings.Contains(v, "example-w") || strings.Contains(v, "acme-migrate") || strings.Contains(v, "review-pr") {
		t.Errorf("example の木:\n%s", v)
	}
}

// addDeepChild は名前の長い孫（t96）を足して、エージェントを読み直す
func (d *dash) addDeepChild(t *testing.T) {
	t.Helper()
	d.fake().Terminals = append(d.fake().Terminals, hc.Terminal{Address: "t96", Name: "acme-doc-gen-split-plan-long-name", Agent: "claude-code",
		Parent: "t1b", State: "live", Status: "working", Template: "worker", Title: "文書の生成を分ける"})
	d.m = step(t, d.m, d.m.loadAgents()())
}

// 一覧の各行に terminal の ID を、字下げの前に幅を揃えて出す。幅が狭いときは名前を縮め、ID は残す
func TestAgentRowsShowID(t *testing.T) {
	for _, c := range []struct {
		name   string
		layout string
		w, h   int
		want   []string
	}{
		{"wide", LayoutWide, 120, 40, []string{" t0a acme  done 5 分前  acme の司令塔", " t1b   acme-migrate  working", " t96     acme-doc-gen-split-plan-long-name", " t1d   acme-forgot  done"}},
		{"wide の狭い幅", LayoutWide, 70, 40, []string{" t0a acme  done", " t96     acme-doc-gen-split-plan…  working"}},
		{"column", LayoutColumn, 60, 50, []string{" t0a acme  done 5 分前", " t96     acme-doc-gen-split-plan-long-name  working"}},
		{"column の狭い幅", LayoutColumn, 40, 50, []string{" t0a acme  done", " t96     acme-doc-gen-split-…  working"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := dashSetup(t, c.w, c.h)
			d.m.layout = c.layout
			d.addDeepChild(t)
			v := d.m.plain()
			checkSize(t, v, c.w, c.h)
			for _, want := range c.want {
				if !strings.Contains(v, want) {
					t.Errorf("画面に %q が無い", want)
				}
			}
			if t.Failed() {
				t.Log("\n" + v)
			}
		})
	}
}

// キューの詳細に、本文などに出る terminal の ID を一覧の名前に引いて出す。一覧の address と完全に一致した語だけを拾う
func TestQueueDetailResolvesAgentIDs(t *testing.T) {
	d := dashSetup(t, 120, 40)
	d.addDeepChild(t)
	st, _ := d.reg.Store("acme")
	if _, err := st.Add(queue.AddInput{Type: "fyi", Priority: "P2", Area: "blog", From: "acme", Title: "t96に依頼しました",
		Summary: "子 t96 が計画を書いている。t1b は実装中。t43 は前の子。the tui t0aa"}); err != nil {
		t.Fatal(err)
	}
	d.reload(t)
	for range 5 {
		if d.m.detail != nil && d.m.detail.Title == "t96に依頼しました" {
			break
		}
		d.key(t, "j")
	}
	if d.m.detail == nil || d.m.detail.Title != "t96に依頼しました" {
		t.Fatal("項目を選べない")
	}
	got := d.m.agentRefs(d.m.detail.Title, d.m.detail.Summary)
	if want := "t96 = acme-doc-gen-split-plan-long-name（working） · t1b = acme-migrate（working）"; got != want {
		t.Errorf("agentRefs = %q, want %q", got, want)
	}
	if v := d.m.plain(); !strings.Contains(v, "terminal: t96 = acme-doc-gen-split-plan-long-name（working）") {
		t.Errorf("詳細に対応が出ない:\n%s", v)
	}
	// 本文に ID が無い項目には出さない
	if s := d.m.agentRefs("published_at を移すか"); s != "" {
		t.Errorf("ID の無い本文で %q", s)
	}
	// 名前の無い terminal は ID と状態だけ
	d.focusAgents(t)
	d.key(t, ".")
	if s := d.m.agentRefs("t0z を見る"); s != "t0z（シェル）" {
		t.Errorf("名前の無い terminal: %q", s)
	}
}
