package request

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/inari111/hcq/internal/hc"
	"github.com/inari111/hcq/internal/rex"
)

func TestLinkChild(t *testing.T) {
	s, now := newStore(t)
	r1, _ := s.Add(AddInput{Title: "記事 API の移行"})
	*now = now.Add(time.Minute)
	r2, _ := s.Add(AddInput{Title: "調査"})

	*now = now.Add(time.Minute)
	linkedAt := *now
	res, err := s.LinkChild(r1.ID, "acme-migrate", "block:m")
	if err != nil || !res.Added || len(res.MovedFrom) != 0 {
		t.Fatalf("足す: %+v, %v", res, err)
	}
	want := []LinkedChild{{Name: "acme-migrate", Block: "block:m", StartedAt: linkedAt}}
	if got, _ := s.Get(r1.ID); !slices.Equal(got.LinkedChildren, want) || !got.UpdatedAt.Equal(linkedAt) {
		t.Fatalf("足したあと = %+v", got)
	}

	// 同じ block ID を 2 回足しても 1 件のまま。起動した時刻も変えない
	*now = now.Add(time.Minute)
	if res, err := s.LinkChild(r1.ID, "acme-migrate", "block:m"); err != nil || res.Added {
		t.Fatalf("2 回目: %+v, %v", res, err)
	}
	if got, _ := s.Get(r1.ID); !slices.Equal(got.LinkedChildren, want) {
		t.Fatalf("2 回目のあと = %+v", got.LinkedChildren)
	}

	// 同じ名前でも block ID が違えば、別の子（同じ名前で起動し直した worker）
	if res, err := s.LinkChild(r1.ID, "acme-migrate", "block:m2"); err != nil || !res.Added {
		t.Fatalf("同じ名前で別の block: %+v, %v", res, err)
	}

	// 別の依頼に紐づいていた block ID は、そちらから外して移す。起動した時刻は付け直した時刻になる
	*now = now.Add(time.Minute)
	res, err = s.LinkChild(r2.ID, "acme-migrate", "block:m")
	if err != nil || !res.Added || !slices.Equal(res.MovedFrom, []string{r1.ID}) {
		t.Fatalf("移す: %+v, %v", res, err)
	}
	if got, _ := s.Get(r1.ID); len(got.LinkedChildren) != 1 || got.LinkedChildren[0].Block != "block:m2" {
		t.Fatalf("移したあとの元の依頼 = %+v", got.LinkedChildren)
	}
	if got, _ := s.Get(r2.ID); len(got.LinkedChildren) != 1 || !got.LinkedChildren[0].StartedAt.Equal(*now) {
		t.Fatalf("移したあとの先の依頼 = %+v", got.LinkedChildren)
	}
}

func TestLinkChildRefuses(t *testing.T) {
	s, _ := newStore(t)
	open, _ := s.Add(AddInput{Title: "x"})
	closed, _ := s.Add(AddInput{Title: "y"})
	if _, err := s.Set(closed.ID, SetInput{State: StateDone}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LinkChild("20261115-0000-01", "acme-x", "block:x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("依頼が無い: %v", err)
	}
	if _, err := s.LinkChild(closed.ID, "acme-x", "block:x"); !errors.Is(err, ErrClosed) {
		t.Errorf("閉じた依頼: %v", err)
	}
	for _, c := range []struct{ name, block, want string }{
		{"", "block:x", "名前が空"},
		{"acme-commander", "block:x", "司令塔"},
		{"acme-x y", "block:x", "空白"},
		{"acme-x\ny", "block:x", "空白"},
		{"acme-x\u3000y", "block:x", "空白"},
		{"acme-x", "", "block:"},
		{"acme-x", "window:x", "block:"},
		{"acme-x", "block:", "block:"},
	} {
		if _, err := s.LinkChild(open.ID, c.name, c.block); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("LinkChild(%q, %q) = %v。%q を含むエラーにする", c.name, c.block, err, c.want)
		}
	}
	if got, _ := s.Get(open.ID); len(got.LinkedChildren) != 0 {
		t.Fatalf("断ったのに足した: %+v", got.LinkedChildren)
	}
}

// 閉じた依頼の記録は書き換えない。済んだ依頼に紐づいた block を、終わっていない依頼に足しても、済んだ依頼からは外さない
func TestLinkChildKeepsClosedRecords(t *testing.T) {
	s, _ := newStore(t)
	old, _ := s.Add(AddInput{Title: "済んだ"})
	if _, err := s.LinkChild(old.ID, "acme-x", "block:x"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Set(old.ID, SetInput{State: StateDone}); err != nil {
		t.Fatal(err)
	}
	before, _ := s.Get(old.ID)
	cur, _ := s.Add(AddInput{Title: "いまの"})
	if res, err := s.LinkChild(cur.ID, "acme-x", "block:x"); err != nil || !res.Added || len(res.MovedFrom) != 0 {
		t.Fatalf("%+v, %v", res, err)
	}
	if after, _ := s.Get(old.ID); !slices.Equal(after.LinkedChildren, before.LinkedChildren) || !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatalf("済んだ依頼を書き換えた: %+v", after)
	}
}

func TestLoadRexChildren(t *testing.T) {
	at := time.Date(2026, 12, 9, 22, 47, 13, 0, time.Local)
	started := at.Add(-time.Hour)
	f := &rex.Fake{Sessions: []rex.FakeSession{{Name: "acme", Tabs: []rex.FakeTab{
		rex.ClaudeTab("acme-commander", "block:c", "idle", at),
		{Name: "acme-migrate", Panes: []rex.FakePane{{Block: "block:m", Records: []rex.Record{{App: rex.AppClaude, State: "working", Msg: "移行している", UpdatedAt: at}}}}},
		rex.ShellTab("acme-survey", "block:s"),              // Claude Code が終わり、シェルとして残ったタブ
		rex.ClaudeTab("acme-forgot", "block:f", "done", at), // 紐づけ忘れ
		rex.ClaudeTab("acme-old", "block:o", "working", at), // 済んだ依頼の子
		rex.ShellTab("acme-tui", "block:t"),                 // hcq の画面のタブ
	}}}}
	reqs := []Request{
		{ID: "r1", State: StateWorking, LinkedChildren: []LinkedChild{
			{Name: "acme-migrate", Block: "block:m", StartedAt: started},
			{Name: "acme-survey", Block: "block:s", StartedAt: started},
			{Name: "acme-gone", Block: "block:g", StartedAt: started}, // タブを閉じた子
		}},
		{ID: "r2", State: StateWaiting},
		{ID: "r0", State: StateDone, LinkedChildren: []LinkedChild{{Name: "acme-old", Block: "block:o", StartedAt: started}}},
	}
	c := LoadRexChildren("acme", rex.ReadSession(t.Context(), f, "acme"), reqs)
	if !c.OK() {
		t.Fatal(c.Err)
	}
	got := c.ByRequest["r1"]
	if len(got) != 3 {
		t.Fatalf("r1 = %+v", got)
	}
	// 動いている子は、ボードが読む 4 つ（Name・Live・Status・StatusAt）を Rex の記録で埋める
	if m := got[0]; m.Address != "block:m" || m.Name != "acme-migrate" || !m.Live() || m.Status != "working" ||
		!m.StatusAt().Equal(at) || m.Title != "移行している" ||
		*m.Rex != (rex.Place{Session: "acme", Tab: "acme-migrate", Block: "block:m", StartedAt: started, Capture: "rex capture -s acme -w acme-migrate --trim"}) {
		t.Errorf("動いている子 = %+v %+v", m, m.Rex)
	}
	// Claude Code が終わった子（シェルとして残ったタブ）と、タブを閉じた子は、終わった子
	for _, e := range got[1:] {
		if e.Live() || e.Status != "" || !e.StatusAt().IsZero() || e.State != hc.StateFinished || e.Rex == nil || e.Rex.Tab != e.Name {
			t.Errorf("終わった子 = %+v %+v", e, e.Rex)
		}
	}
	if r2, ok := c.ByRequest["r2"]; !ok || r2 == nil || len(r2) != 0 {
		t.Errorf("r2 = %#v %v", r2, ok)
	}
	if _, ok := c.ByRequest["r0"]; ok {
		t.Error("済んだ依頼の子を読んだ")
	}
	// 紐づかない子は、Claude Code が動いていて、どの依頼の記録にも無く（済んだ依頼も含む）、司令塔でもないもの
	if len(c.Unlinked) != 1 || c.Unlinked[0].Name != "acme-forgot" || !c.Unlinked[0].Live() || c.Unlinked[0].Status != "done" ||
		c.Unlinked[0].Rex == nil || !c.Unlinked[0].Rex.StartedAt.IsZero() {
		t.Errorf("紐づかない子 = %+v", c.Unlinked)
	}
	// セッションの一覧 1 回、タブの一覧 1 回、ペインごとに状態 1 回
	if calls := f.CallList(); len(calls) != 8 || calls[0] != "ls" || calls[1] != "window ls acme" {
		t.Errorf("呼び出し = %v", calls)
	}
}

// 印を置いてから司令塔を起動するまで、Rex のセッション <org> は無い。そのあいだは「読めない」ではなく「子なし」
func TestLoadRexChildrenWithoutSession(t *testing.T) {
	f := &rex.Fake{Sessions: []rex.FakeSession{{Name: "other", Tabs: []rex.FakeTab{rex.ClaudeTab("other-x", "block:x", "working", time.Now())}}}}
	reqs := []Request{
		{ID: "r1", State: StateWorking},
		{ID: "r2", State: StateWorking, LinkedChildren: []LinkedChild{{Name: "acme-a", Block: "block:a"}}},
	}
	c := LoadRexChildren("acme", rex.ReadSession(t.Context(), f, "acme"), reqs)
	if !c.OK() || len(c.ByRequest["r1"]) != 0 || len(c.Unlinked) != 0 {
		t.Fatalf("%+v", c)
	}
	// 記録にある子は、Rex に無いので終わった子
	if got := c.ByRequest["r2"]; len(got) != 1 || got[0].Live() || got[0].Name != "acme-a" {
		t.Fatalf("r2 = %+v", got)
	}
	if calls := f.CallList(); !slices.Equal(calls, []string{"ls"}) {
		t.Fatalf("呼び出し = %v", calls)
	}
}

func TestLoadRexChildrenErrors(t *testing.T) {
	reqs := []Request{{ID: "r1", State: StateWorking, LinkedChildren: []LinkedChild{{Name: "acme-a", Block: "block:a"}}}}

	// rex が無い・サーバーが止まっているときは、子なしにせず、読めないとする
	f := &rex.Fake{Err: errors.New("rex ls: exit status 1: サーバーにつながらない")}
	if c := LoadRexChildren("acme", rex.ReadSession(t.Context(), f, "acme"), reqs); c.OK() || !strings.Contains(c.Err.Error(), "サーバーにつながらない") {
		t.Fatalf("%+v", c)
	}

	// ペイン 1 つでも状態を読めなければ、その org は読めないとする（動いている子を、終わった子と見誤らないため）
	f = &rex.Fake{
		Sessions:  []rex.FakeSession{{Name: "acme", Tabs: []rex.FakeTab{rex.ClaudeTab("acme-a", "block:a", "working", time.Now())}}},
		StatusErr: map[string]error{"block:a": errors.New("timeout")},
	}
	if c := LoadRexChildren("acme", rex.ReadSession(t.Context(), f, "acme"), reqs); c.OK() {
		t.Fatalf("%+v", c)
	}
}

// 名前が <org>- で始まらないタブ（手で起動した Claude Code など）も、紐づかない子に出る。出たものは紐づけられる
func TestOddNameChildCanBeLinked(t *testing.T) {
	f := &rex.Fake{Sessions: []rex.FakeSession{{Name: "acme", Tabs: []rex.FakeTab{rex.ClaudeTab("scratch", "block:x", "idle", time.Now())}}}}
	c := LoadRexChildren("acme", rex.ReadSession(t.Context(), f, "acme"), nil)
	if !c.OK() || len(c.Unlinked) != 1 || c.Unlinked[0].Name != "scratch" {
		t.Fatalf("%+v", c)
	}
	s, _ := newStore(t)
	r, _ := s.Add(AddInput{Title: "x"})
	if res, err := s.LinkChild(r.ID, "scratch", "block:x"); err != nil || !res.Added {
		t.Fatalf("%+v, %v", res, err)
	}
	reqs, _ := s.List(true)
	c = LoadRexChildren("acme", rex.ReadSession(t.Context(), f, "acme"), reqs)
	if len(c.Unlinked) != 0 || len(c.ByRequest[r.ID]) != 1 || !c.ByRequest[r.ID][0].Live() {
		t.Fatalf("紐づけたあと = %+v", c)
	}
}
