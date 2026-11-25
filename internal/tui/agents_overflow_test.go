package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/inari111/hcq/internal/hc"
	"github.com/inari111/hcq/internal/queue"
)

// overflowSetup は、1 列（--layout column）の all で、エージェントの区画に全部が収まらない状態を作る。
// hc ls は address の順に並ぶので、いちばん新しく立てた司令塔（globex）が木の最後に来る。
// 司令塔は acme（子 2）・audit（hcq の知らない org の司令塔。子 1）・globex（子 1）の 3 つ
func overflowSetup(t *testing.T, w, h int) *dash {
	t.Helper()
	d := dashSetup(t, w, h)
	d.m.layout = LayoutColumn
	f := d.fake()
	f.Terminals = append(f.Terminals,
		hc.Terminal{Address: "t2a", Name: "audit", Agent: "claude-code", State: "live", Status: "done", Template: "commander"},
		hc.Terminal{Address: "t2b", Name: "audit-pr1", Agent: "claude-code", Parent: "t2a", State: "live", Status: "working", Template: "worker"},
		hc.Terminal{Address: "t2c", Name: "acme-sync", Agent: "claude-code", Parent: "t0a", State: "live", Status: "working", Template: "worker"},
		hc.Terminal{Address: "t2d", Name: "acme-review", Agent: "claude-code", Parent: "t0a", State: "live", Status: "done", Template: "worker"},
		hc.Terminal{Address: "t3p", Name: "globex", Agent: "claude-code", State: "live", Status: "working", Template: "commander"},
		hc.Terminal{Address: "t3q", Name: "globex-agents", Agent: "claude-code", Parent: "t3p", State: "live", Status: "working", Template: "worker",
			Labels: map[string]string{"org": "globex"}},
	)
	// キューを長くして、区画の高さをキューに取られるようにする
	st, _ := d.reg.Store("acme")
	for i := range 12 {
		if _, err := st.Add(queue.AddInput{Type: "fyi", Priority: "P2", Area: "test", From: "acme", Title: fmt.Sprintf("知らせ %d", i+1)}); err != nil {
			t.Fatal(err)
		}
	}
	d.reload(t)
	return d
}

// agentsPane は 1 列の画面のうち、エージェントの区画（次の区画の見出しまで）を返す
func agentsPane(v string) string {
	i := strings.Index(v, "エージェント")
	if i < 0 {
		return ""
	}
	rest := v[i:]
	if j := strings.Index(rest, "進行中"); j >= 0 {
		rest = rest[:j]
	}
	return rest
}

// エージェントの区画に全部が収まらなくても、どの司令塔（木の根）も区画から消えない。
// 前は木の末尾から切れていたので、いちばん新しい司令塔とその子がまとめて見えなくなっていた
func TestAgentsOverflowKeepsEveryCommander(t *testing.T) {
	for _, size := range [][2]int{{100, 40}, {90, 34}, {60, 30}} {
		w, h := size[0], size[1]
		d := overflowSetup(t, w, h)
		if n := len(d.m.agents.Nodes); n != 9 {
			t.Fatalf("all のエージェントは 9 のはず: %d", n)
		}
		v := d.m.plain()
		checkSize(t, v, w, h)
		pane := agentsPane(v)
		if !strings.Contains(pane, "（") {
			t.Fatalf("%dx%d: 区画に全部が収まっていて、溢れる場合を試せていない:\n%s", w, h, v)
		}
		checkRoots(t, pane, fmt.Sprintf("%dx%d", w, h))
		// 入らない子は、根ごとに 1 行に畳む。見出しにも畳んだ数を出す（幅が狭いと見出しは切れる）
		if !strings.Contains(pane, "… 子 ") || (w >= 90 && !strings.Contains(pane, "を畳んだ）")) {
			t.Errorf("%dx%d: 畳んだ子の行か見出しの知らせが無い", w, h)
		}
		if t.Failed() {
			t.Log("\n" + v)
		}
	}
	// 100x40（いつもの再現条件）では、globex と audit の子は出て、acme の残り 3 つ（working 1）を 1 行に畳む
	d := overflowSetup(t, 100, 40)
	pane := agentsPane(d.m.plain())
	for _, want := range []string{" t1b   acme-migrate  working", "       … 子 3（working 1）", " t2b   audit-pr1  working", " t3q   globex-agents  working", "（子 3 を畳んだ）"} {
		if !strings.Contains(pane, want) {
			t.Errorf("100x40 の区画に %q が無い:\n%s", want, pane)
		}
	}
}

// checkRoots は区画に、司令塔 acme・audit・globex の行がすべて出ているかを見る（ID で見る。名前は幅で切れることがある）
func checkRoots(t *testing.T, pane, where string) {
	t.Helper()
	for _, name := range []string{"t0a acme", "t2a audit", "t3p globex"} {
		id, rest, _ := strings.Cut(name, " ")
		if !strings.Contains(pane, " "+id+" ") || !strings.Contains(pane, rest) {
			t.Errorf("%s: 司令塔 %s がエージェントの区画に出ていない:\n%s", where, name, pane)
		}
	}
}

// tabsList はタブの画面のうち、左の一覧（各行の「│」より前）を返す。右の詳細に出る名前を拾わないように
func tabsList(v string) string {
	var out []string
	for _, l := range strings.Split(v, "\n") {
		if i := strings.Index(l, "│"); i >= 0 {
			l = l[:i]
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

// 区画を選んで j / k で動かすと、畳んだ子も選んだ行として出る。そのときも根は消えない。
// 1 列（詳細あり・詳細なし・タブ）とダッシュボードで確かめる。区画を選ぶと高さが回るので、子を足して必ず溢れさせる
func TestAgentsOverflowFocusedShowsSelected(t *testing.T) {
	fastScreen(t)
	for _, c := range []struct {
		layout string
		w, h   int
		kind   layoutKind
	}{
		{LayoutColumn, 100, 40, layoutColumn},
		{LayoutColumn, 60, 20, layoutColumn},
		{LayoutWide, 120, 30, layoutWide},
		{LayoutColumn, 60, 12, layoutTabs},
	} {
		where := fmt.Sprintf("%s %dx%d", c.layout, c.w, c.h)
		d := overflowSetup(t, c.w, c.h)
		d.m.layout = c.layout
		f := d.fake()
		for i := range 25 {
			f.Terminals = append(f.Terminals, hc.Terminal{Address: fmt.Sprintf("t7%02d", i), Name: fmt.Sprintf("acme-w%02d", i), Agent: "claude-code",
				Parent: "t0a", State: "live", Status: "done", Template: "worker"})
		}
		d.reload(t)
		d.m = step(t, d.m, tea.WindowSizeMsg{Width: c.w, Height: c.h})
		if k := d.m.layoutKind(); k != c.kind {
			t.Fatalf("%s: 画面の形が %v（want %v）", where, k, c.kind)
		}
		d.focusAgents(t)
		nodes := d.m.agents.Nodes
		for i := range nodes {
			n := d.m.selAgentNode()
			if n == nil || n.Address != nodes[i].Address {
				t.Fatalf("%s: %d 行目を選べていない", where, i)
			}
			v := d.m.plain()
			checkSize(t, v, c.w, c.h)
			pane := tabsList(v)
			if c.kind != layoutTabs {
				pane = agentsPane(v)
			}
			// 溢れていて、畳んだ（隠した）ことが区画の中に出ている。タブは見出しが無いので一覧の最後の行に出す
			if !strings.Contains(pane, "… 子 ") || (c.kind == layoutTabs && !strings.Contains(pane, "を畳んだ") && !strings.Contains(pane, "を隠した")) {
				t.Errorf("%s: 畳んだ印が無い（溢れていない？）:\n%s", where, v)
			}
			// タブは一覧の幅が狭く名前が切れるので、ID で見る
			if !strings.Contains(pane, " "+n.Address+" ") || (c.kind != layoutTabs && !strings.Contains(pane, n.Name+"  ")) {
				t.Errorf("%s: 選んだ %s（%s）が区画に出ていない:\n%s", where, n.Address, n.Name, v)
			}
			checkRoots(t, pane, where+" "+n.Name+" を選んだとき")
			d.key(t, "j")
		}
	}
}

// 根だけでも区画の高さを超えるときは、子孫をすべて隠して根だけを並べ、選んでいる行が見えるように切る
func TestAgentsOverflowTooManyRoots(t *testing.T) {
	fastScreen(t)
	d := overflowSetup(t, 100, 20)
	f := d.fake()
	for i := range 8 {
		root := fmt.Sprintf("t5%c", 'a'+i)
		f.Terminals = append(f.Terminals,
			hc.Terminal{Address: root, Name: fmt.Sprintf("org%d", i), Agent: "claude-code", State: "live", Status: "done", Template: "commander"},
			hc.Terminal{Address: fmt.Sprintf("t6%c", 'a'+i), Name: fmt.Sprintf("org%d-w", i), Agent: "claude-code", Parent: root, State: "live", Status: "working", Template: "worker"},
		)
	}
	d.reload(t)
	v := d.m.plain()
	checkSize(t, v, 100, 20)
	pane := agentsPane(v)
	// 子孫のある根には、隠した子の数を根の行に添える。畳んだ行（字下げした「… 子」）は置かない
	if !strings.Contains(pane, " acme  done 5 分前  … 子 4（working 2）") || !strings.Contains(pane, " audit  done  … 子 1（working 1）") ||
		!strings.Contains(pane, "を隠した · 1〜") || strings.Contains(pane, "acme-migrate") || strings.Contains(pane, "│       …") {
		t.Errorf("根だけを並べていない:\n%s", v)
	}
	// 最後の根まで j で動かすと、その根が見える。子孫を選ぶと、根のすぐ下に出る
	d.focusAgents(t)
	for range 30 {
		if d.m.selAgentNode().Name == "org7" {
			break
		}
		d.key(t, "j")
	}
	if pane := agentsPane(d.m.plain()); !strings.Contains(pane, " org7  ") || strings.Contains(pane, " acme  ") {
		t.Errorf("最後の根を選んだとき:\n%s", pane)
	}
	d.key(t, "j")
	if pane := agentsPane(d.m.plain()); !strings.Contains(pane, " org7  ") || !strings.Contains(pane, "org7-w  ") {
		t.Errorf("最後の根の子を選んだとき:\n%s", pane)
	}
}

// 行が根の数より多く、根と畳んだ行の数より少ないときは、畳んだ行を置けない根の行に、隠した子の数を添える。
// 畳んだ行は根の順に配るので、置けないのは後ろの根（いちばん新しい司令塔）。その子が知らせなしに消えないようにする
func TestAgentsOverflowRootWithoutFoldLine(t *testing.T) {
	d := overflowSetup(t, 100, 40)
	f := d.fake()
	f.Terminals = nil
	for i := range 4 {
		root := fmt.Sprintf("t8%d", i)
		f.Terminals = append(f.Terminals, hc.Terminal{Address: root, Name: fmt.Sprintf("org%d", i), Agent: "claude-code", State: "live", Status: "done", Template: "commander"})
		for j := range 2 {
			f.Terminals = append(f.Terminals, hc.Terminal{Address: fmt.Sprintf("t%c%d", 'a'+i, j), Name: fmt.Sprintf("org%d-w%d", i, j), Agent: "claude-code",
				Parent: root, State: "live", Status: "working", Template: "worker"})
		}
	}
	d.reload(t)
	entries, sel := d.m.agentRows(80)
	// 根 4 つと、畳んだ行 2 つの 6 行
	lines, note := d.m.agentWindow(80, entries, sel, 6)
	got := ansi.Strip(strings.Join(lines, "\n"))
	if len(lines) != 6 || note != "（子 8 を畳んだ）" {
		t.Errorf("行数 %d・見出し %q:\n%s", len(lines), note, got)
	}
	for _, want := range []string{
		" t80 org0  done",
		" t80 org0  done\n       … 子 2（working 2）\n t81 org1  done\n       … 子 2（working 2）\n t82",
		" t82 org2  done  … 子 2（working 2）",
		" t83 org3  done  … 子 2（working 2）",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("%q が無い:\n%s", want, got)
		}
	}
	if strings.Count(got, "… 子 2（working 2）") != 4 {
		t.Errorf("どの根にも、隠した子の知らせが 1 つずつあるはず:\n%s", got)
	}
}
