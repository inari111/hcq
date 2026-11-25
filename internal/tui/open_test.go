package tui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/inari111/hcq/internal/herdr"
)

// fakeOpen は openTab を差し替え、呼ばれた引数を記録する
func fakeOpen(t *testing.T, opened herdr.Opened, err error) *[]herdr.OpenRequest {
	t.Helper()
	var got []herdr.OpenRequest
	orig := openTab
	openTab = func(ctx context.Context, r herdr.OpenRequest) (herdr.Opened, error) {
		if _, ok := ctx.Deadline(); !ok {
			t.Error("時間切れが付いていない")
		}
		got = append(got, r)
		return opened, err
	}
	t.Cleanup(func() { openTab = orig })
	return &got
}

// press はキーを押し、返ったコマンドを実行して、その結果も渡す
func (d *dash) press(t *testing.T, key string) {
	t.Helper()
	next, cmd := d.m.Update(runes(key))
	d.m = next.(Model)
	if cmd != nil {
		d.m = step(t, d.m, cmd())
	}
}

func TestAgentsOpenInHerdr(t *testing.T) {
	d := dashSetup(t, 120, 40)
	got := fakeOpen(t, herdr.Opened{TabID: "w1:t3", Typed: true}, nil)
	d.m.herdrWS = "w1"
	d.focusAgents(t)
	d.selectAgent(t, "acme")
	d.press(t, "o")
	if len(*got) != 1 {
		t.Fatalf("openTab の呼び出し = %+v", *got)
	}
	r := (*got)[0]
	cwd := d.m.selAgentNode().Cwd
	if r.Workspace != "w1" || r.Label != "hc:acme" || r.Cwd != cwd || cwd == "" ||
		r.Line != ` hc attach t0a; hc get t0a | grep -q '"state": *"live"' && exit` || !slices.Equal(r.Argv, []string{"hc", "attach", "t0a"}) {
		t.Errorf("openTab の引数 = %+v", r)
	}
	if !strings.Contains(d.m.status, "hc:acme のタブで開いた") {
		t.Errorf("状態行 = %q", d.m.status)
	}
}

func TestAgentsOpenUsesIDWithoutName(t *testing.T) {
	// 名前の無い terminal（素のシェル t0z）は ID をタブの名前にする
	d := dashSetup(t, 120, 40)
	got := fakeOpen(t, herdr.Opened{TabID: "w1:t3", Typed: true}, nil)
	d.m.herdrWS = "w1"
	d.focusAgents(t)
	d.key(t, ".")
	d.reload(t)
	d.key(t, "k", "k", "k", "k", "k")
	d.selectAgent(t, "t0z")
	d.press(t, "o")
	if len(*got) != 1 || (*got)[0].Label != "hc:t0z" || (*got)[0].Line != ` hc attach t0z; hc get t0z | grep -q '"state": *"live"' && exit` {
		t.Errorf("openTab の引数 = %+v", *got)
	}
}

func TestAgentsOpenRefuses(t *testing.T) {
	d := dashSetup(t, 120, 40)
	got := fakeOpen(t, herdr.Opened{}, nil)
	d.focusAgents(t)
	d.selectAgent(t, "acme-migrate")
	// herdr の外では開かない
	d.press(t, "o")
	if len(*got) != 0 || !strings.Contains(d.m.status, "herdr の中で動いていないので開けない（t で入る・y でコピー）") {
		t.Errorf("herdr の外で開こうとした: %+v %q", *got, d.m.status)
	}
	// hcq 自身が動いている terminal は開かない
	d.m.herdrWS, d.m.self = "w1", "t1b"
	d.press(t, "o")
	if len(*got) != 0 || !strings.Contains(d.m.status, "開かない") {
		t.Errorf("自分の terminal を開こうとした: %+v %q", *got, d.m.status)
	}
	// 終わった terminal は開かない
	d.m.self = ""
	d.addFinished()
	d.key(t, "tab")
	d.reload(t)
	d.selectAgent(t, "acme-finished")
	d.press(t, "o")
	if len(*got) != 0 || !strings.Contains(d.m.status, "acme-finished は終わった terminal なので入れない・開けない") {
		t.Errorf("終わった terminal を開こうとした: %+v %q", *got, d.m.status)
	}
	// 進行中の区画では o はタブを開かない（キューの区画の o は証跡を開く動きのままで、既存のテストで見る）
	d.key(t, "v")
	if d.m.focus != paneRequests {
		t.Fatalf("focus = %v", d.m.focus)
	}
	d.press(t, "o")
	if len(*got) != 0 {
		t.Errorf("進行中の区画で o がタブを開いた: %+v", *got)
	}
}

func TestAgentsOpenIgnoresSecondPressWhileOpening(t *testing.T) {
	// 開いている途中にもう一度 o を押しても、Open を並べて走らせない（同じ名前のタブが 2 つできるのを防ぐ）
	d := dashSetup(t, 120, 40)
	got := fakeOpen(t, herdr.Opened{TabID: "w1:t3", Typed: true}, nil)
	d.m.herdrWS = "w1"
	d.focusAgents(t)
	d.selectAgent(t, "acme")
	next, first := d.m.Update(runes("o"))
	d.m = next.(Model)
	next, second := d.m.Update(runes("o"))
	d.m = next.(Model)
	if first == nil || second != nil || !strings.Contains(d.m.status, "開いている途中") {
		t.Fatalf("2 回目の o: cmd=%v status=%q", second, d.m.status)
	}
	d.m = step(t, d.m, first())
	if len(*got) != 1 || !strings.Contains(d.m.status, "hc:acme のタブで開いた") {
		t.Fatalf("openTab の呼び出し = %+v status=%q", *got, d.m.status)
	}
	// 終わったあとは、また開ける
	d.press(t, "o")
	if len(*got) != 2 {
		t.Errorf("終わったあとの o で開かない: %+v", *got)
	}
}

func TestOpenDoneStatus(t *testing.T) {
	cases := []struct {
		msg  openDoneMsg
		want string
	}{
		{openDoneMsg{label: "hc:acme", opened: herdr.Opened{TabID: "w1:t3", Typed: true}}, "hc:acme のタブで開いた（ctrl+\\ で抜けるとタブも閉じる）"},
		{openDoneMsg{label: "hc:acme", opened: herdr.Opened{TabID: "w1:t2", Existing: true}}, "hc:acme のタブへ移った"},
		{openDoneMsg{label: "hc:acme", opened: herdr.Opened{TabID: "w1:t2", Existing: true, Typed: true}}, "hc:acme のタブへ移り、hc attach を打ち込み直した"},
		{openDoneMsg{label: "hc:acme", opened: herdr.Opened{TabID: "w1:t2", Existing: true, Busy: true}}, "hc:acme のタブへ移った（別のプログラムが動いているので hc attach は打ち込んでいない）"},
		{openDoneMsg{label: "hc:acme", err: errors.New("herdr tab list: workspace w1 not found")}, "herdr で開けない: herdr tab list: workspace w1 not found"},
	}
	d := dashSetup(t, 120, 40)
	for _, c := range cases {
		next, _ := d.m.Update(c.msg)
		if got := next.(Model).status; got != c.want {
			t.Errorf("状態行 = %q, want %q", got, c.want)
		}
	}
}

func TestAgentDetailShowsOpenKey(t *testing.T) {
	d := dashSetup(t, 120, 40)
	d.focusAgents(t)
	d.selectAgent(t, "acme-migrate")
	if v := d.m.agentDetail(200, 60); !strings.Contains(v, "o 新しいタブで開く（herdr）") {
		t.Errorf("live の行の詳細に o の案内が無い:\n%s", v)
	}
	d.addFinished()
	d.key(t, "tab")
	d.reload(t)
	d.selectAgent(t, "acme-finished")
	if v := d.m.agentDetail(200, 60); strings.Contains(v, "o 新しいタブで開く") {
		t.Errorf("終わった行の詳細に o の案内が出た:\n%s", v)
	}
}

var _ tea.Msg = openDoneMsg{}
