package tui

import (
	"os"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/inari111/hcq/internal/hc"
	"github.com/inari111/hcq/internal/overview"
	"github.com/inari111/hcq/internal/rex"
)

// dashRex は、dashSetup の example を Rex で動く org にする。example の依頼に子 example-unit3 を紐づけ、
// 子とタブを Rex の作り物から読むようにする。acme は今までどおり hc で動く
func dashRex(t *testing.T) (*dash, *rex.Fake) {
	t.Helper()
	d := dashSetup(t, 120, 40)
	markRex(t, d.reg, "example")
	es, err := d.src.Requests("example")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := es.LinkChild(d.reqs["記事 API の移行"], "example-unit3", "block:u"); err != nil { // example の依頼は acme のこれと同じ id
		t.Fatal(err)
	}
	at := d.src.Now().Add(-3 * time.Minute)
	rf := &rex.Fake{Sessions: []rex.FakeSession{{Name: "example", Tabs: []rex.FakeTab{
		rex.ClaudeTab("example-commander", "block:c", "idle", at),
		{Name: "example-unit3", Panes: []rex.FakePane{{Block: "block:u",
			Records: []rex.Record{{App: rex.AppClaude, State: "working", Msg: "テストを書いている", UpdatedAt: at}}, Screen: "> 作業中\n⏺ テストを書いている\n"}}},
		rex.ClaudeTab("example-forgot", "block:f", "done", at),
		rex.ShellTab("example-tui", "block:t"),
	}}}}
	rx := &rex.Reader{Client: rf}
	d.src.Rex = rx
	d.src.Agents.Rex = rx
	d.src.Agents.Queues = d.reg
	d.reload(t)
	return d, rf
}

func TestRexOrgChildrenInRequests(t *testing.T) {
	d, _ := dashRex(t)
	d.switchTo(t, "example")
	d.selectRequest(t, "example の依頼")
	v := d.m.plain()
	for _, want := range []string{"子 example-unit3  working", "（Rex のセッション example のタブ。開くのは Rex.app で）",
		"example-unit3  working  テストを書いている", "y 子の画面を読む rex capture"} {
		if !strings.Contains(v, want) {
			t.Errorf("画面に %q が無い:\n%s", want, v)
		}
	}
	// 進行中の区画の行（幅で切らずに見る）。司令塔と、Claude Code の動いていないタブは、紐づかない子に出ない
	entries, _ := d.m.requestRows(300)
	var rows []string
	for _, e := range entries {
		rows = append(rows, ansi.Strip(strings.Join(e, "\n")))
	}
	all := strings.Join(rows, "\n")
	if !strings.Contains(all, "依頼に紐づかない子 1: example-forgot（Rex の子は hcq req child で紐づける）") {
		t.Errorf("進行中の区画の行:\n%s", all)
	}
	for _, unwanted := range []string{"example-commander", "example-tui", "読めない"} {
		if strings.Contains(all, unwanted) {
			t.Errorf("進行中の区画に %q が出た:\n%s", unwanted, all)
		}
	}
	// y は hc attach ではなく、子の画面を読む rex capture のコマンドを写す
	c := copied(t)
	d.key(t, "y")
	if len(*c) != 1 || (*c)[0] != "rex capture -s example -w example-unit3 --trim" || !strings.Contains(d.m.status, "開くのは Rex.app で、Rex のセッション example のタブ example-unit3") {
		t.Errorf("コピー = %v、status %q", *c, d.m.status)
	}
}

func TestRexOrgUnreadableKeepsHCOrg(t *testing.T) {
	d, rf := dashRex(t)
	rf.Err = os.ErrDeadlineExceeded
	d.reload(t)
	v := d.m.plain()
	// all の一覧で、Rex で動く org の依頼にだけ「Rex から読めない」と出し、hc で動く org の子は出し続ける
	for _, want := range []string{"子 （Rex から読めない）", "子 acme-migrate  working"} {
		if !strings.Contains(v, want) {
			t.Errorf("画面に %q が無い:\n%s", want, v)
		}
	}
}

func TestRexOrgAgents(t *testing.T) {
	d, _ := dashRex(t)
	d.switchTo(t, "example")
	fastScreen(t)
	d.focusAgents(t)
	v := d.m.plain()
	// 司令塔を根、worker を子にした木。ID の列には何も出さない。Claude Code の動いていないタブは隠す
	for _, want := range []string{"example-commander  idle 3 分前", "  example-unit3  working 3 分前  テストを書い", "example-forgot  done", "シェル 1 隠し"} {
		if !strings.Contains(v, want) {
			t.Errorf("エージェントの区画に %q が無い:\n%s", want, v)
		}
	}
	if strings.Contains(v, "block:") || strings.Contains(v, "example-tui") {
		t.Errorf("block ID か、隠すはずのシェルが出た:\n%s", v)
	}
	d.selectAgent(t, "example-unit3")
	d.screen(t)
	v = d.m.plain()
	for _, want := range []string{"Rex のセッション example のタブ example-unit3", "画面の末尾（rex capture）", "⏺ テストを書いている",
		"t・o Rex.app で開く場所を出す（hcq からは開かない）", "画面を読む rex capture をコピー"} {
		if !strings.Contains(v, want) {
			t.Errorf("詳細に %q が無い:\n%s", want, v)
		}
	}
	// t と o は hc attach も herdr も使わず、開く場所を出すだけ
	var attached []string
	orig := attachCommand
	attachCommand = func(address string) tea.Cmd { attached = append(attached, address); return nil }
	t.Cleanup(func() { attachCommand = orig })
	for _, k := range []string{"t", "o"} {
		d.key(t, k)
		if !strings.Contains(d.m.status, "Rex.app で、Rex のセッション example のタブ example-unit3 を開く（hcq からは開かない）") {
			t.Errorf("%s の status = %q", k, d.m.status)
		}
	}
	if len(attached) != 0 {
		t.Errorf("hc attach を呼んだ: %v", attached)
	}
	c := copied(t)
	d.key(t, "y")
	if len(*c) != 1 || (*c)[0] != "rex capture -s example -w example-unit3 --trim" {
		t.Errorf("コピー = %v", *c)
	}
}

// 全部の org に印があるときは、画面の読み直し（依頼の区画とエージェントの区画）で hc を 1 回も呼ばない
func TestAllRexOrgsCallNoHC(t *testing.T) {
	d, _ := dashRex(t)
	markRex(t, d.reg, "acme")
	d.fake().Calls = nil
	d.reload(t)
	d.switchTo(t, "acme")
	d.switchTo(t, "example")
	fastScreen(t)
	d.focusAgents(t)
	d.screen(t)
	if calls := d.fake().Calls; len(calls) != 0 {
		t.Fatalf("hc を呼んだ: %v", calls)
	}
}

// 終わった子と生きている子がいるときは、進行中の一覧の 1 行目に生きている子を出す（y で写す子と同じ）
func TestChildSummaryPrefersLive(t *testing.T) {
	var m Model
	r := overview.RequestView{Children: []hc.Terminal{
		{Address: "block:a", Name: "example-ok1", State: hc.StateFinished},
		{Address: "block:b", Name: "example-ok2", State: hc.StateLive, Status: "done"},
	}}
	if got := m.childSummary(r); got != "子 example-ok2  done ほか 1" {
		t.Errorf("childSummary = %q", got)
	}
}
