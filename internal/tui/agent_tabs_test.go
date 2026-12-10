package tui

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/inari111/hcq/internal/deliver"
	"github.com/inari111/hcq/internal/hc"
)

// addReview は、queue も requests も無い org review の司令塔（org のラベルが無い）と子（org=review のラベルがある）を足す。
// 実物の review の司令塔（template が commander、ラベル無し）と同じ形
func (d *dash) addReview() {
	f := d.fake()
	f.Terminals = append(f.Terminals,
		hc.Terminal{Address: "t2r", Name: "review", Agent: "claude-code", State: "live", Status: "done", Template: "commander"},
		hc.Terminal{Address: "t2s", Name: "review-pr", Agent: "claude-code", Parent: "t2r", State: "live", Status: "working", Template: "worker",
			Labels: map[string]string{"org": "review"}},
	)
}

// removeReview は review の司令塔と子をいなくする（hc ls に出なくなる）
func (d *dash) removeReview() {
	f := d.fake()
	f.Terminals = slices.DeleteFunc(f.Terminals, func(t hc.Terminal) bool { return t.Address == "t2r" || t.Address == "t2s" })
}

// switchTo は ] で org を進めて、表示中の org を want にする
func (d *dash) switchTo(t *testing.T, want string) {
	t.Helper()
	for range len(d.m.orgs) + 1 {
		if d.m.org == want {
			return
		}
		d.key(t, "]")
		d.reload(t)
	}
	t.Fatalf("org %q に切り替えられない（orgs %v）", want, d.m.orgs)
}

func TestAgentOnlyOrgGetsTab(t *testing.T) {
	d := dashSetup(t, 120, 40)
	d.addReview()
	d.reload(t)
	// 既存の org（queue か requests がある）の並びはそのままで、review は後ろに足す
	if want := []string{"acme", "example", "review"}; !slices.Equal(d.m.orgs, want) {
		t.Fatalf("orgs = %v, want %v", d.m.orgs, want)
	}
	if v := d.m.plain(); !strings.Contains(v, " all  acme  example  review ") {
		t.Errorf("ヘッダーに review のタブが無い:\n%s", v)
	}

	d.switchTo(t, "review")
	v := d.m.plain()
	// ラベルの無い司令塔も、名前（= org）で review の木に入る。子はラベルで入る
	for _, want := range []string{" review  done", "review-pr", "この org はキューを使っていない", "この org は進行中を記録していない"} {
		if !strings.Contains(v, want) {
			t.Errorf("review に %q が無い:\n%s", want, v)
		}
	}
	for _, bad := range []string{"acme-migrate", "published_at を移すか", "記事 API の移行"} {
		if strings.Contains(v, bad) {
			t.Errorf("review にほかの org の %q が出た:\n%s", bad, v)
		}
	}
	if strings.Contains(d.m.status, "all に戻した") {
		t.Errorf("review を選んだのに all に戻った: %q", d.m.status)
	}
	// タブに出すために queue/ や requests/ を作らない
	if _, err := os.Stat(filepath.Join(d.reg.Root, "review")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("review のディレクトリができた: %v", err)
	}
}

func TestAgentOnlyOrgTabStaysWhileOtherOrgSelected(t *testing.T) {
	// acme を選んでいる間は、エージェントの区画を acme で絞って読む。それでも review のタブは残る
	d := dashSetup(t, 120, 40)
	d.addReview()
	d.reload(t)
	d.switchTo(t, "acme")
	d.reload(t)
	if !slices.Contains(d.m.orgs, "review") {
		t.Errorf("acme を選んでいる間に review のタブが消えた: %v", d.m.orgs)
	}
}

func TestAgentOnlyOrgTabDisappears(t *testing.T) {
	// all を選んでいるときに司令塔がいなくなると、review のタブが消える
	d := dashSetup(t, 120, 40)
	d.addReview()
	d.reload(t)
	d.removeReview()
	d.reload(t)
	if want := []string{"acme", "example"}; !slices.Equal(d.m.orgs, want) {
		t.Errorf("orgs = %v, want %v", d.m.orgs, want)
	}
	if v := d.m.plain(); strings.Contains(v, " review ") {
		t.Errorf("いなくなった review のタブが残った:\n%s", v)
	}
}

func TestSelectedAgentOnlyOrgDisappears(t *testing.T) {
	// review を選んでいる間に司令塔がいなくなったら、落ちずに all に戻る
	d := dashSetup(t, 120, 40)
	d.addReview()
	d.reload(t)
	d.switchTo(t, "review")
	d.removeReview()
	d.reload(t)
	if d.m.org != "" {
		t.Fatalf("org = %q, want all", d.m.org)
	}
	if !strings.Contains(d.m.status, "all に戻した") {
		t.Errorf("all に戻したことを知らせない: %q", d.m.status)
	}
	d.reload(t)
	v := d.m.plain()
	for _, want := range []string{"published_at を移すか", "acme-migrate"} {
		if !strings.Contains(v, want) {
			t.Errorf("all に戻った後に %q が無い:\n%s", want, v)
		}
	}
	// 戻った後も ] / [ で回れる
	d.key(t, "[")
	d.reload(t)
	if d.m.org != "example" {
		t.Errorf("[ で example に行かない: %q", d.m.org)
	}
}

func TestAgentOnlyOrgTabSurvivesHCError(t *testing.T) {
	// hc ls が一時的に失敗しても、前回読めた司令塔の org のタブは残す（all に飛ばない）
	d := dashSetup(t, 120, 40)
	d.addReview()
	d.reload(t)
	d.switchTo(t, "review")
	d.fake().Err = errors.New("hc が応えない")
	d.reload(t)
	if d.m.org != "review" || !slices.Contains(d.m.orgs, "review") {
		t.Errorf("hc ls の失敗で review から外れた: org %q orgs %v", d.m.org, d.m.orgs)
	}
}

func TestFinishedCommanderGetsNoTab(t *testing.T) {
	// tab（すべて表示）では hc ls --all で終わった terminal も読む。終わった司令塔だけの org はタブに出さない
	d := dashSetup(t, 120, 40)
	d.addReview()
	for i, x := range d.fake().Terminals {
		if x.Address == "t2r" || x.Address == "t2s" {
			d.fake().Terminals[i].State = "finished"
		}
	}
	d.key(t, "tab")
	d.reload(t)
	if slices.Contains(d.m.orgs, "review") {
		t.Errorf("終わった司令塔の review がタブに出た: %v", d.m.orgs)
	}
}

func TestAgentOnlyOrgKeptUntilAgentsLoaded(t *testing.T) {
	// エージェントを一度も読めていない間は、キューの一覧に無い org でも all に戻さない（起動直後に一覧が先に届いたとき）
	d := dashSetup(t, 120, 40)
	d.addReview()
	m := d.m
	m.org, m.agentsOK, m.agentOrgs = "review", false, nil
	m = step(t, m, m.loadList()())
	if m.org != "review" {
		t.Fatalf("エージェントを読む前に all に戻った: %q（%s）", m.org, m.status)
	}
	m = step(t, m, m.loadAgents()())
	if m.org != "review" || !slices.Contains(m.orgs, "review") {
		t.Errorf("エージェントを読んだ後: org %q orgs %v", m.org, m.orgs)
	}
}

func TestOrgKeptWhenAgentsFailBeforeList(t *testing.T) {
	// 起動の直後に、エージェントの読み取りの失敗（hc が無いなど）がキューの一覧より先に届いても、表示中の org を all に戻さない。
	// キューの一覧を一度も読めていない間は、その org にキューがあるかが分からないため
	d := dashSetup(t, 120, 40)
	d.fake().Err = errors.New("hc が見つからない")
	m := New(&deliver.Service{Queues: d.reg, Sender: &fakeSender{}}, "acme").WithSource(d.src).WithLayout(LayoutAuto)
	m = step(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	m = step(t, m, m.loadAgents()())
	if m.org != "acme" {
		t.Fatalf("キューの一覧より先にエージェントの失敗が届いて、all に戻った: %q（%s）", m.org, m.status)
	}
	m = step(t, m, m.loadList()())
	if m.org != "acme" || !slices.Contains(m.orgs, "acme") {
		t.Fatalf("キューの一覧を読んだ後: org %q orgs %v（%s）", m.org, m.orgs, m.status)
	}
}

func TestAgentOnlyOrgWithPlans(t *testing.T) {
	// --plans のときも、司令塔だけの org を選べる。プランの区画は空で、読み込みのエラーを出さない。ディレクトリも作らない
	d := dashSetupPlans(t, 120, 40)
	d.addReview()
	d.reload(t)
	d.switchTo(t, "review")
	if d.m.plansErr != "" {
		t.Errorf("review のプランが読めない: %s", d.m.plansErr)
	}
	if v := d.m.plain(); strings.Contains(v, "読み込めない") || strings.Contains(v, "記事 API の移行") {
		t.Errorf("review のプランの区画:\n%s", v)
	}
	if _, err := os.Stat(filepath.Join(d.reg.Root, "review")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("review のディレクトリができた: %v", err)
	}
}

func TestDirModeGetsNoAgentTabs(t *testing.T) {
	// --dir のときはキュー 1 つだけを扱うので、司令塔の org をタブに足さない
	d := dashSetup(t, 120, 40)
	d.addReview()
	d.reg.Dir = filepath.Join(d.reg.Root, "acme", "queue")
	d.reload(t)
	if slices.Contains(d.m.orgs, "review") {
		t.Errorf("--dir で review のタブが出た: %v", d.m.orgs)
	}
}
