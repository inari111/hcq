package rex

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// 実物の出力（確かめ用の Rex のサーバーで集めたもの）を、id を短くして使う
const (
	lsOut = `{"sessions":[{"session_id":"session:01a25b0e-c8ad","label":"u3trial"},{"session_id":"session:01a24f9b-ffa5","label":"other"}]}`

	windowsOut = `{"revision":3,"session_id":"session:01a25b0e-c8ad","label":"u3trial","active_window_id":"window:w1",
"windows":[
 {"window_id":"window:w1","label":"u3trial-commander","focused_block_id":"block:b1",
  "layers":[{"layer_id":"layer:l1","kind":"tiled","bounds":[0,0,1,1],"layout":{"rect":[0,0,1,1],"block_id":"block:b1"},
   "blocks":[{"block_id":"block:b1","label":"shell","creator_name":"com.superlogical.terminal","flavor":"com.superlogical.terminal.shell","host_id":"h"}]}]},
 {"window_id":"window:w2","label":"u3trial-ok1","focused_block_id":"block:b3",
  "layers":[{"layer_id":"layer:l2","kind":"tiled","bounds":[0,0,1,1],"layout":{"rect":[0,0,1,1],"block_id":"block:b2"},
   "blocks":[{"block_id":"block:b2","label":"shell","creator_name":"com.superlogical.terminal","flavor":"com.superlogical.terminal.shell","host_id":"h"},
             {"block_id":"block:b3","label":"shell","creator_name":"com.superlogical.terminal","flavor":"com.superlogical.terminal.shell","host_id":"h"}]}]}
]}`

	workingOut = `{"records":[{"state":"working","app":"claude-code","effective_app":"claude-code","msg":"テストを走らせている","updated_at":"2026-12-09T22:28:04.180239+09:00","owner":{"pid":36166,"name":"2.1.340"}}]}`
	doneOut    = `{"records":[{"state":"done","app":"claude-code","effective_app":"claude-code","updated_at":"2026-12-09T22:47:13.610258+09:00","owner":{"pid":71180,"name":"2.1.340"}}]}`
	// 裏のコマンドを動かしたままターンを終えると、裏のコマンドごとに id の付いた記録が増える（design.md の表）
	bgOut    = `{"records":[{"id":"bg-1","state":"working","app":"claude-code","msg":"1 shell still running","updated_at":"2026-12-09T22:50:00+09:00"},{"state":"blocked","kind":"question","app":"claude-code","msg":"どちらにしますか","updated_at":"2026-12-09T22:50:01+09:00"}]}`
	emptyOut = `{"records":[]}`
)

// stub は rex の代わりに、呼ばれた引数を覚えて、決まった出力を返す
type stub struct {
	calls [][]string
	out   map[string]string // 引数（--autostart=false を除く）を空白でつないだもの → 出力
	err   map[string]error
}

func (s *stub) run(_ context.Context, args []string) ([]byte, error) {
	s.calls = append(s.calls, args)
	key := strings.Join(args[1:], " ")
	if err := s.err[key]; err != nil {
		return nil, err
	}
	out, ok := s.out[key]
	if !ok {
		return nil, errors.New("知らない呼び出し: " + key)
	}
	return []byte(out), nil
}

func TestCLIAlwaysPassesNoAutostart(t *testing.T) {
	s := &stub{out: map[string]string{
		"ls --json":                   lsOut,
		"window ls -s u3trial --json": windowsOut,
		"block call -s u3trial -b block:b1 program_status": workingOut,
		"capture -s u3trial -b block:b1 --trim":            "> ok\n",
	}}
	c := CLI{Run: s.run}
	ctx := t.Context()
	if _, err := c.List(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Windows(ctx, "u3trial"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Status(ctx, "u3trial", "block:b1"); err != nil {
		t.Fatal(err)
	}
	if got, err := c.Capture(ctx, "u3trial", "block:b1"); err != nil || got != "> ok\n" {
		t.Fatalf("Capture = %q, %v", got, err)
	}
	if len(s.calls) != 4 {
		t.Fatalf("呼び出し %d 回: %v", len(s.calls), s.calls)
	}
	for _, args := range s.calls {
		// 止めたサーバーを起動し直さないよう、どの呼び出しにも --autostart=false を付ける
		if args[0] != "--autostart=false" {
			t.Errorf("先頭が --autostart=false でない: %v", args)
		}
	}
}

func TestCLIRejectsFlagLikeTargets(t *testing.T) {
	s := &stub{}
	c := CLI{Run: s.run}
	ctx := t.Context()
	if _, err := c.Windows(ctx, "-s"); err == nil {
		t.Error("セッション名 -s を通した")
	}
	if _, err := c.Status(ctx, "u3trial", ""); err == nil {
		t.Error("空の block を通した")
	}
	if _, err := c.Capture(ctx, "--json", "block:b1"); err == nil {
		t.Error("セッション名 --json を通した")
	}
	if len(s.calls) != 0 {
		t.Fatalf("rex を呼んだ: %v", s.calls)
	}
}

func TestParse(t *testing.T) {
	ss, err := ParseList([]byte(lsOut))
	if err != nil || len(ss) != 2 || ss[0].Label != "u3trial" || ss[0].ID != "session:01a25b0e-c8ad" {
		t.Fatalf("ParseList = %+v, %v", ss, err)
	}
	if _, err := ParseList([]byte(`{}`)); err == nil {
		t.Error("sessions の無い出力を通した")
	}

	ws, err := ParseWindows([]byte(windowsOut))
	if err != nil || len(ws) != 2 {
		t.Fatalf("ParseWindows = %+v, %v", ws, err)
	}
	if w := ws[1]; w.Label != "u3trial-ok1" || w.ID != "window:w2" || w.Focused != "block:b3" || len(w.Blocks) != 2 ||
		w.Blocks[0].ID != "block:b2" || w.Blocks[1].Creator != "com.superlogical.terminal" {
		t.Fatalf("2 つ目のタブ = %+v", w)
	}
	if _, err := ParseWindows([]byte(`{"label":"x"}`)); err == nil {
		t.Error("windows の無い出力を通した")
	}

	rs, err := ParseStatus([]byte(workingOut))
	if err != nil || len(rs) != 1 {
		t.Fatalf("ParseStatus = %+v, %v", rs, err)
	}
	want := time.Date(2026, 12, 9, 22, 28, 4, 180239000, time.FixedZone("", 9*3600))
	if r := rs[0]; r.State != "working" || r.App != AppClaude || r.Msg != "テストを走らせている" || !r.UpdatedAt.Equal(want) {
		t.Fatalf("記録 = %+v", r)
	}
	if rs, err := ParseStatus([]byte(emptyOut)); err != nil || len(rs) != 0 {
		t.Fatalf("空の記録 = %+v, %v", rs, err)
	}
	if _, err := ParseStatus([]byte(`{"state":"done"}`)); err == nil {
		t.Error("records の無い出力を通した")
	}
}

func TestClaudeUsesRootRecord(t *testing.T) {
	rs, err := ParseStatus([]byte(bgOut))
	if err != nil {
		t.Fatal(err)
	}
	// 裏のコマンドの記録（id 付き）は使わない。根の記録の state が、エージェントの状態
	r, ok := Claude(rs)
	if !ok || r.State != "blocked" || r.Kind != "question" || r.Msg != "どちらにしますか" {
		t.Fatalf("Claude = %+v, %v", r, ok)
	}
	if _, ok := Claude([]Record{{App: "other", State: "working"}, {ID: "x", App: AppClaude, State: "working"}}); ok {
		t.Error("ほかのアプリの記録か、id の付いた記録を、Claude Code の根の記録とみなした")
	}
	if _, ok := Claude(nil); ok {
		t.Error("記録が無いのに、Claude Code が動いているとみなした")
	}
}

func TestReadSessions(t *testing.T) {
	at := time.Date(2026, 12, 9, 22, 47, 13, 0, time.Local)
	f := &Fake{Sessions: []FakeSession{
		{Name: "u3trial", Tabs: []FakeTab{
			ClaudeTab("u3trial-commander", "block:b1", "done", at),
			ShellTab("u3trial-tui", "block:b2"),
			{Name: "u3trial-split", Panes: []FakePane{
				{Block: "block:b3"},
				{Block: "block:b4", Records: []Record{{App: AppClaude, State: "working", Msg: "調べている", UpdatedAt: at}}},
				{Block: "block:b5", Creator: "com.example.browser"},
			}},
		}},
		{Name: "other", Tabs: []FakeTab{ClaudeTab("other-commander", "block:o1", "idle", at)}},
	}}
	got := ReadSessions(t.Context(), f, []string{"u3trial", "missing"})
	if len(got) != 2 {
		t.Fatalf("結果 %d 件", len(got))
	}
	u := got[0]
	if u.Name != "u3trial" || !u.Exists || u.Err != nil || len(u.Panes) != 5 {
		t.Fatalf("u3trial = %+v", u)
	}
	byBlock := map[string]Pane{}
	for _, p := range u.Panes {
		byBlock[p.Block] = p
	}
	if p := byBlock["block:b1"]; p.Tab != "u3trial-commander" || p.Claude == nil || p.Claude.State != "done" || !p.Claude.UpdatedAt.Equal(at) {
		t.Errorf("司令塔のペイン = %+v", p)
	}
	if p := byBlock["block:b2"]; p.Claude != nil {
		t.Errorf("シェルのタブで Claude Code が動いているとみなした: %+v", p)
	}
	if p := byBlock["block:b4"]; p.Tab != "u3trial-split" || p.Claude == nil || p.Claude.Msg != "調べている" {
		t.Errorf("分けたタブの 2 つ目のペイン = %+v", p)
	}
	// 印の付いた org の Rex のセッションがまだ無いのは、読めなかったのではない（単位 4 で org を移す途中は必ずこうなる）
	if m := got[1]; m.Name != "missing" || m.Exists || m.Err != nil || len(m.Panes) != 0 {
		t.Fatalf("missing = %+v", m)
	}
	// セッションがあるかは rex ls だけで決め、無いセッションには window ls を呼ばない。
	// ターミナルでないペイン（block:b5）には program_status を聞かない。名前に無いセッション（other）は読まない
	calls := f.CallList()
	if calls[0] != "ls" || slices.Contains(calls, "window ls missing") || slices.Contains(calls, "status u3trial block:b5") ||
		slices.Contains(calls, "window ls other") || slices.Contains(calls, "status other block:o1") {
		t.Fatalf("呼び出し = %v", calls)
	}
	if n := countPrefix(calls, "ls"); n != 1 {
		t.Fatalf("rex ls を %d 回呼んだ: %v", n, calls)
	}
}

func TestReadSessionsErrors(t *testing.T) {
	at := time.Now()
	sessions := []FakeSession{
		{Name: "a", Tabs: []FakeTab{ClaudeTab("a-commander", "block:a1", "done", at), ClaudeTab("a-w", "block:a2", "working", at)}},
		{Name: "b", Tabs: []FakeTab{ClaudeTab("b-commander", "block:b1", "done", at)}},
	}

	// rex ls が失敗したら、全部のセッションが読めない
	f := &Fake{Sessions: sessions, Err: errors.New("rex ls: exit status 1: サーバーにつながらない")}
	for _, s := range ReadSessions(t.Context(), f, []string{"a", "b"}) {
		if s.Err == nil || s.Exists {
			t.Fatalf("rex ls が失敗したのに %+v", s)
		}
	}

	// ペイン 1 つの program_status が失敗したら、そのセッションだけが読めない（動いている子を、終わったと見誤らないため）
	f = &Fake{Sessions: sessions, StatusErr: map[string]error{"block:a2": errors.New("timeout")}}
	got := ReadSessions(t.Context(), f, []string{"a", "b"})
	if got[0].Err == nil || !strings.Contains(got[0].Err.Error(), "a-w") {
		t.Fatalf("a = %+v", got[0])
	}
	if got[1].Err != nil || len(got[1].Panes) != 1 || got[1].Panes[0].Claude == nil {
		t.Fatalf("b = %+v", got[1])
	}
}

func TestInstalledFallback(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", t.TempDir()) // rex の無い PATH
	if _, err := (CLI{}).path(); err == nil || !strings.Contains(err.Error(), "rex が見つからない") {
		t.Fatalf("rex がどこにも無いのに %v", err)
	}
	p := Installed()
	if !strings.HasPrefix(p, home) || !strings.HasSuffix(p, filepath.Join("Rex Server.app", "Contents", "MacOS", "rex")) {
		t.Fatalf("Installed = %s", p)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := (CLI{}).path(); err != nil || got != p {
		t.Fatalf("PATH に無いときは Rex の置き場所を使う: %q, %v", got, err)
	}
	if got, err := (CLI{Path: "/x/rex"}).path(); err != nil || got != "/x/rex" {
		t.Fatalf("Path を指したときはそれを使う: %q, %v", got, err)
	}
}

func countPrefix(calls []string, prefix string) int {
	n := 0
	for _, c := range calls {
		if c == prefix || strings.HasPrefix(c, prefix+" ") {
			n++
		}
	}
	return n
}

func TestFindClaude(t *testing.T) {
	at := time.Now()
	f := &Fake{Sessions: []FakeSession{{Name: "acme", Tabs: []FakeTab{
		ClaudeTab("acme-a", "block:a", "working", at),
		ShellTab("acme-shell", "block:s"),
		{Name: "acme-split", Panes: []FakePane{{Block: "block:p1"}, {Block: "block:p2", Records: []Record{{App: AppClaude, State: "idle"}}}}},
		{Name: "acme-two", Panes: []FakePane{
			{Block: "block:t1", Records: []Record{{App: AppClaude, State: "idle"}}},
			{Block: "block:t2", Records: []Record{{App: AppClaude, State: "working"}}},
		}},
	}}}}
	st := ReadSession(t.Context(), f, "acme")
	if p, err := FindClaude(st, "acme-a"); err != nil || p.Block != "block:a" {
		t.Errorf("acme-a = %+v, %v", p, err)
	}
	// 分けたタブでは、Claude Code が動いているペインを選ぶ
	if p, err := FindClaude(st, "acme-split"); err != nil || p.Block != "block:p2" {
		t.Errorf("acme-split = %+v, %v", p, err)
	}
	for tab, want := range map[string]string{
		"acme-none":  "タブ acme-none が無い",
		"acme-shell": "Claude Code が動いていない",
		"acme-two":   "2 個動いている",
	} {
		if _, err := FindClaude(st, tab); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s = %v。%q を含むエラーにする", tab, err, want)
		}
	}
	if _, err := FindClaude(ReadSession(t.Context(), f, "blog"), "blog-a"); err == nil || !strings.Contains(err.Error(), "セッション blog が無い") {
		t.Errorf("セッションが無い = %v", err)
	}
	broken := ReadSession(t.Context(), &Fake{Err: errors.New("サーバーにつながらない")}, "acme")
	if _, err := FindClaude(broken, "acme-a"); err == nil || !strings.Contains(err.Error(), "サーバーにつながらない") {
		t.Errorf("読めない = %v", err)
	}
}

func TestReaderShares(t *testing.T) {
	at := time.Now()
	f := &Fake{Sessions: []FakeSession{
		{Name: "a", Tabs: []FakeTab{ClaudeTab("a-commander", "block:a1", "idle", at)}},
		{Name: "b", Tabs: []FakeTab{ClaudeTab("b-commander", "block:b1", "idle", at)}},
	}}
	now := at
	r := &Reader{Client: f, TTL: 3 * time.Second, Now: func() time.Time { return now }}
	ctx := t.Context()
	if st := r.Session(ctx, "a"); st.Err != nil || len(st.Panes) != 1 {
		t.Fatalf("a = %+v", st)
	}
	// TTL の中では使い回す。まだ読んでいないセッションだけを読み、rex ls はそのぶん 1 回
	now = now.Add(2 * time.Second)
	got := r.Sessions(ctx, []string{"a", "b", "a"})
	if got[0].Name != "a" || got[1].Name != "b" || got[2].Name != "a" || got[1].Err != nil {
		t.Fatalf("Sessions = %+v", got)
	}
	if calls := f.CallList(); countPrefix(calls, "ls") != 2 || countPrefix(calls, "window ls a") != 1 || countPrefix(calls, "window ls b") != 1 {
		t.Fatalf("呼び出し = %v", calls)
	}
	// TTL を過ぎたら読み直す（b は 2 秒の時点で読んだ）
	now = now.Add(4 * time.Second)
	r.Session(ctx, "b")
	if calls := f.CallList(); countPrefix(calls, "window ls b") != 2 {
		t.Fatalf("TTL を過ぎても読み直さない: %v", calls)
	}

	// 読めなかった結果も使い回す
	f2 := &Fake{Err: errors.New("サーバーにつながらない")}
	r2 := &Reader{Client: f2, TTL: 3 * time.Second, Now: func() time.Time { return now }}
	r2.Session(ctx, "a")
	if st := r2.Session(ctx, "a"); st.Err == nil || len(f2.CallList()) != 1 {
		t.Fatalf("読めなかった結果を使い回さない: %+v %v", st, f2.CallList())
	}

	// TTL が 0 なら使い回さない
	f3 := &Fake{}
	r3 := &Reader{Client: f3}
	r3.Session(ctx, "a")
	r3.Session(ctx, "a")
	if n := len(f3.CallList()); n != 2 {
		t.Fatalf("TTL 0 で使い回した: %v", f3.CallList())
	}

	// 口が無いときは、読めないとする（子なしにしない）
	var none *Reader
	if st := none.Session(ctx, "a"); !errors.Is(st.Err, ErrNotConfigured) {
		t.Fatalf("nil の Reader = %+v", st)
	}
	if _, err := none.Capture(ctx, "a", "block:a1"); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("nil の Reader の Capture = %v", err)
	}
}

func TestPlace(t *testing.T) {
	p := NewPlace("acme", "acme-migrate", "block:m")
	if p.Capture != "rex capture -s acme -w acme-migrate --trim" || p.Where() != "Rex のセッション acme のタブ acme-migrate" {
		t.Fatalf("%+v %q", p, p.Where())
	}
	if got := NewPlace("acme", "it's mine", "block:x").Capture; got != `rex capture -s acme -w 'it'\''s mine' --trim` {
		t.Fatalf("空白と引用符のあるタブ名 = %s", got)
	}
}
