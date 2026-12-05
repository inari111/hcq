package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/inari111/hcq/internal/deliver"
	"github.com/inari111/hcq/internal/queue"
)

type fakeSender struct{ sent []string }

func (f *fakeSender) Send(_ context.Context, _, msg string) error {
	f.sent = append(f.sent, msg)
	return nil
}

// setup は acme のキューに decision を 1 件置き、それを選んで詳細まで読んだ画面を返す
func setup(t *testing.T, w, h int) (Model, *fakeSender, *queue.Store, queue.Item) {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "acme", "queue"), 0o700); err != nil {
		t.Fatal(err)
	}
	reg := &queue.Registry{Root: root}
	st, err := reg.Store("acme")
	if err != nil {
		t.Fatal(err)
	}
	it, err := st.Add(queue.AddInput{
		Type: "decision", Priority: "P1", Area: "blog", From: "acme", Title: "published_at を移すか",
		Options: []queue.Option{{Key: "A", Label: "そのまま"}, {Key: "B", Label: "移す"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	fs := &fakeSender{}
	m := New(&deliver.Service{Queues: reg, Sender: fs}, "acme")
	m = step(t, m, tea.WindowSizeMsg{Width: w, Height: h})
	items, err := reg.List("acme", queue.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	m = step(t, m, listMsg{org: "acme", items: items, orgs: []string{"acme"}})
	if m.detail == nil {
		t.Fatal("詳細を読めていない")
	}
	return m, fs, st, it
}

// step は msg を渡し、返ってきたコマンドが詳細の読み込みや回答なら、その結果も渡す
func step(t *testing.T, m Model, msg tea.Msg) Model {
	t.Helper()
	next, cmd := m.Update(msg)
	m = next.(Model)
	if cmd == nil {
		return m
	}
	switch got := cmd().(type) {
	case detailMsg, doneMsg, agentsMsg:
		return step(t, m, got)
	}
	return m
}

// runes は文字のキー。端末から届くときと同じく、Text に文字が入る（String() は Text を返す）
func runes(s string) tea.KeyPressMsg {
	r := []rune(s)
	return tea.KeyPressMsg{Code: r[0], Text: s}
}

// beforeCursor は、View の本物のカーソルがある行のうち、カーソルより左の文字を返す。カーソルが無ければ失敗にする
func beforeCursor(t *testing.T, m Model) string {
	t.Helper()
	v := m.View()
	if v.Cursor == nil {
		t.Fatal("入力中なのに本物のカーソルが無い")
	}
	lines := strings.Split(ansi.Strip(v.Content), "\n")
	if v.Cursor.Y >= len(lines) {
		t.Fatalf("カーソルの行 %d が画面（%d 行）の外", v.Cursor.Y, len(lines))
	}
	return ansi.Truncate(lines[v.Cursor.Y], v.Cursor.X, "")
}

// plain は画面の文字列から色の列を落としたもの。テストは中身の文字だけを見る
func (m Model) plain() string { return ansi.Strip(m.render()) }

var (
	ctrlJ    = tea.KeyPressMsg{Code: 'j', Mod: tea.ModCtrl}
	altEnter = tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModAlt}
	enter    = tea.KeyPressMsg{Code: tea.KeyEnter}
	escKey   = tea.KeyPressMsg{Code: tea.KeyEscape}
	tabKey   = tea.KeyPressMsg{Code: tea.KeyTab}
	upKey    = tea.KeyPressMsg{Code: tea.KeyUp}
)

func TestDraftKeepsNewlines(t *testing.T) {
	m, fs, st, it := setup(t, 80, 24)
	for _, k := range []tea.Msg{
		runes("c"),
		runes("1 行目"), ctrlJ,
		runes("2 行目"), altEnter,
		tea.PasteMsg{Content: "3 行目\r4 行目\r\n"},
		runes("5 行目"),
		enter,
	} {
		m = step(t, m, k)
	}
	want := "1 行目\n2 行目\n3 行目\n4 行目\n5 行目"
	if m.mode != modeNormal {
		t.Fatalf("Enter で入力欄が閉じていない: mode = %d", m.mode)
	}
	if got := m.drafts[itemKey("acme", it.ID)]; got != want {
		t.Fatalf("下書き = %q, want %q", got, want)
	}

	// c で開き直すと、カーソルは末尾にある
	m = step(t, m, runes("c"))
	if m.input.String() != want || m.input.pos != len([]rune(want)) {
		t.Fatalf("開き直した入力 = %q pos %d", m.input.String(), m.input.pos)
	}
	m = step(t, m, escKey)

	// 下書きは次の回答に付き、改行のまま保存される
	m = step(t, m, runes("1"))
	got, _, err := st.Get(it.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Answer == nil || got.Answer.Comment != want {
		t.Fatalf("保存されたコメント = %+v", got.Answer)
	}
	if len(fs.sent) != 1 || strings.Contains(fs.sent[0], "\n") || !strings.Contains(fs.sent[0], "コメント: 1 行目 2 行目 3 行目 4 行目 5 行目。") {
		t.Fatalf("配達文 = %q", fs.sent)
	}
	data, err := os.ReadFile(filepath.Join(st.Dir, "decisions.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(data), "\n"); n != 1 {
		t.Fatalf("decisions.jsonl が %d 行ある: %q", n, data)
	}
}

func TestRejectReasonKeepsNewlines(t *testing.T) {
	m, _, st, it := setup(t, 80, 24)
	for _, k := range []tea.Msg{runes("r"), runes("理由 1"), ctrlJ, runes("理由 2"), enter} {
		m = step(t, m, k)
	}
	got, _, err := st.Get(it.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Answer == nil || got.Answer.Action != "reject" || got.Answer.Comment != "理由 1\n理由 2" {
		t.Fatalf("回答 = %+v", got.Answer)
	}
}

func TestLongInputStaysOnScreen(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {30, 10}} {
		w, h := size[0], size[1]
		m, _, _, _ := setup(t, w, h)
		m = step(t, m, runes("c"))
		m = step(t, m, runes(strings.Repeat("あ", 500)))
		m = step(t, m, ctrlJ)
		m = step(t, m, runes("最後の行"))

		footer := m.footer()
		for _, l := range strings.Split(footer, "\n") {
			if lw := lipgloss.Width(l); lw > w {
				t.Errorf("%dx%d: 入力欄の行が %d 桁ある: %q", w, h, lw, l)
			}
		}
		if !strings.Contains(footer, "最後の行") || strings.Contains(footer, "█") {
			t.Errorf("%dx%d: カーソルのある最後の行が見えない（か偽のカーソルを描いた）:\n%s", w, h, footer)
		}
		if got := beforeCursor(t, m); got != inputPrefix+"最後の行" {
			t.Errorf("%dx%d: 本物のカーソルの左 = %q", w, h, got)
		}
		if vh := lipgloss.Height(m.plain()); vh > h {
			t.Errorf("%dx%d: 画面が %d 行ある", w, h, vh)
		}

		// 先頭までカーソルを上げても、カーソルの行が見える
		for range 200 {
			m = step(t, m, upKey)
		}
		if m.input.pos >= 10 {
			t.Errorf("%dx%d: 上へ動いていない: pos = %d", w, h, m.input.pos)
		}
		lines, from, _ := m.input.view(m.inputWidth(), m.inputRows())
		if from != 0 || len(lines) == 0 {
			t.Errorf("%dx%d: 先頭の行が出ていない: from = %d", w, h, from)
		}
	}
}

// joined は画面の文字だけをつなげる。折り返しで入った改行や行頭の空白を除いて比べるため
func joined(s string) string {
	return strings.Join(strings.Fields(s), "")
}

func TestDetailWrapsLongMultilineComment(t *testing.T) {
	m, _, _, it := setup(t, 80, 24)
	comment := strings.Repeat("長いコメント", 60) + "\n2 行目の最後"
	draft := strings.Repeat("下書き", 80) + "\n下書きの最後"
	a := &queue.Answer{Action: "choose", Choice: "A", Comment: comment}
	d := *m.detail
	d.Answer = a
	m.detail = &d
	m.drafts[itemKey("acme", it.ID)] = draft

	const w = 40
	full := ansi.Strip(m.detailView(w, 10000))
	for _, l := range strings.Split(full, "\n") {
		if lw := lipgloss.Width(l); lw > w {
			t.Errorf("詳細の行が %d 桁ある: %q", lw, l)
		}
	}
	for _, s := range []string{comment, draft} {
		if !strings.Contains(joined(full), joined(s)) {
			t.Errorf("全文が出ていない: %q", s)
		}
	}

	// 高さが足りなくても、J で下げていけば、画面に最後の行が出る
	reached := false
	for range 100 {
		if strings.Contains(m.plain(), "下書きの最後") {
			reached = true
			break
		}
		m = step(t, m, runes("J"))
	}
	if !reached {
		t.Fatal("J で詳細の最後まで下げられない")
	}
}

func TestFooterShowsRangeOnNarrowScreen(t *testing.T) {
	m, _, _, _ := setup(t, 30, 10)
	m = step(t, m, runes("c"))
	m = step(t, m, runes(strings.Repeat("あ", 200)))
	head := strings.Split(ansi.Strip(m.footer()), "\n")[0]
	lines, from, total := m.input.view(m.inputWidth(), m.inputRows())
	want := fmt.Sprintf("コメント（%d〜%d / %d 行）", from+1, from+len(lines), total)
	if !strings.HasPrefix(head, want) {
		t.Fatalf("1 行目 = %q, want %q で始まる", head, want)
	}
}

// 送っている途中に q を押しても終わらない。終わると、配達の結果を書けずに pending のまま残る
func TestQuitWaitsWhileSending(t *testing.T) {
	m, _, _, _ := setup(t, 120, 30)
	m.busy = true
	next, cmd := m.Update(runes("q"))
	if cmd != nil {
		if _, ok := cmd().(tea.QuitMsg); ok {
			t.Fatal("送っている途中で終わった")
		}
	}
	if next.(Model).status == "" {
		t.Fatal("終わらない理由を出していない")
	}
}
