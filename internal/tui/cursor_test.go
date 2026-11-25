package tui

import (
	"bytes"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// 入力欄を開いているときだけ、端末の本物のカーソルを入力の位置に出す。
// IME（日本語入力）は変換中の文字を本物のカーソルの位置に描くので、ここがずれると入力済みの文字に重なる

func TestCursorHiddenWhenNotEditing(t *testing.T) {
	m, _, _, _ := setup(t, 80, 24)
	if c := m.View().Cursor; c != nil {
		t.Fatalf("入力していないのにカーソルを出した: %+v", c)
	}
	m.help = true
	if c := m.View().Cursor; c != nil {
		t.Fatalf("キー一覧でカーソルを出した: %+v", c)
	}
}

func TestCursorInEveryInputMode(t *testing.T) {
	for _, c := range []struct {
		key  string
		mode mode
	}{{"c", modeDraft}, {"r", modeReject}, {"m", modeReply}} {
		m, _, _, _ := setup(t, 80, 24)
		m = step(t, m, runes(c.key))
		if m.mode != c.mode {
			t.Fatalf("%s で入力欄が開かない: %v", c.key, m.mode)
		}
		if got := beforeCursor(t, m); got != inputPrefix {
			t.Errorf("%s: 空の入力欄のカーソルの左 = %q", c.key, got)
		}
		m = step(t, m, runes("あいう"))
		if got := beforeCursor(t, m); got != inputPrefix+"あいう" {
			t.Errorf("%s: カーソルの左 = %q", c.key, got)
		}
		// 全角 3 字で 6 桁。「│ 」の 2 桁と合わせて 8 桁目
		if x := m.View().Cursor.X; x != 8 {
			t.Errorf("%s: カーソルの桁 = %d", c.key, x)
		}
		m = step(t, m, escKey)
		if cur := m.View().Cursor; cur != nil {
			t.Errorf("%s: Esc で閉じてもカーソルが残る: %+v", c.key, cur)
		}
	}
}

func TestCursorFollowsEditing(t *testing.T) {
	m, _, _, _ := setup(t, 80, 24)
	m = step(t, m, runes("c"))
	m = step(t, m, runes("あいう"))
	m = step(t, m, tea.KeyPressMsg{Code: tea.KeyLeft})
	if got := beforeCursor(t, m); got != inputPrefix+"あい" {
		t.Errorf("← の後のカーソルの左 = %q", got)
	}
	m = step(t, m, runes("x"))
	if got := beforeCursor(t, m); got != inputPrefix+"あいx" {
		t.Errorf("文中に入れた後のカーソルの左 = %q", got)
	}
	y1 := m.View().Cursor.Y
	m = step(t, m, tea.KeyPressMsg{Code: tea.KeyRight})
	m = step(t, m, ctrlJ)
	m = step(t, m, runes("二行目"))
	if got := beforeCursor(t, m); got != inputPrefix+"二行目" {
		t.Errorf("改行の後のカーソルの左 = %q", got)
	}
	// 入力欄が 1 行増えて画面の上へ伸びるので、カーソルの行は最下行のまま、1 行目は 1 つ上に動く
	if y2 := m.View().Cursor.Y; y2 != y1 || y2 != 23 {
		t.Errorf("カーソルの行 = %d → %d（最下行は 23）", y1, y2)
	}
	// 貼り付けた後もカーソルは入力の末尾
	m = step(t, m, tea.PasteMsg{Content: "貼り\r付け"})
	if got := beforeCursor(t, m); got != inputPrefix+"付け" {
		t.Errorf("貼り付けの後のカーソルの左 = %q", got)
	}
}

func TestCursorOnWrappedAndScrolledInput(t *testing.T) {
	m, _, _, _ := setup(t, 30, 24)
	m = step(t, m, runes("c"))
	// 30 桁の画面で「│ 」の後ろは 28 桁。行末の 1 桁を残すので、全角は 1 行に 13 字
	m = step(t, m, runes(strings.Repeat("あ", 13)+"いう"))
	if got := beforeCursor(t, m); got != inputPrefix+"いう" {
		t.Errorf("折り返した行のカーソルの左 = %q", got)
	}
	// 折り返した位置（13 字目の後ろ）は、次の行の先頭として扱う（layoutText の約束）
	for range 2 {
		m = step(t, m, tea.KeyPressMsg{Code: tea.KeyLeft})
	}
	if got := beforeCursor(t, m); got != inputPrefix {
		t.Errorf("折り返し位置のカーソルの左 = %q", got)
	}
	// 入力欄の行数の上限（画面の 3 分の 1）を超えても、カーソルの行が見え、位置が合う
	m = step(t, m, runes(strings.Repeat("え", 200)))
	lines, from, total := m.input.view(m.inputWidth(), m.inputRows())
	if total <= len(lines) {
		t.Fatalf("窓がずれる長さになっていない: %d 行中 %d 行", total, len(lines))
	}
	if beforeCursor(t, m) == "" {
		t.Error("窓がずれたときにカーソルの行が画面に無い")
	}
	for range 300 {
		m = step(t, m, upKey)
	}
	if _, from2, _ := m.input.view(m.inputWidth(), m.inputRows()); from2 != 0 || from == 0 {
		t.Fatalf("先頭へ窓が戻らない: %d → %d", from, from2)
	}
	// ↑ は桁を保つので、カーソルは先頭の行の中のどこか。左に出る文字は、入力の先頭からカーソルまで
	if row, _ := m.input.cursorCell(m.inputWidth(), m.inputRows()); row != 0 {
		t.Errorf("先頭の行にカーソルが無い: %d 行目", row)
	}
	if got, want := beforeCursor(t, m), inputPrefix+string(m.input.buf[:m.input.pos]); got != want {
		t.Errorf("先頭の行のカーソルの左 = %q, want %q", got, want)
	}
}

func TestCursorInEveryLayout(t *testing.T) {
	for _, c := range []struct {
		layout string
		w, h   int
		want   layoutKind
	}{{LayoutWide, 120, 40, layoutWide}, {LayoutColumn, 90, 50, layoutColumn}, {LayoutColumn, 60, 40, layoutColumn}, {LayoutAuto, 80, 24, layoutTabs}} {
		d := dashSetup(t, c.w, c.h)
		d.m.layout = c.layout
		if d.m.layoutKind() != c.want {
			t.Fatalf("%dx%d: 並べ方 %v", c.w, c.h, d.m.layoutKind())
		}
		d.key(t, "m")
		d.m = step(t, d.m, runes("返すコメント"))
		if got := beforeCursor(t, d.m); got != inputPrefix+"返すコメント" {
			t.Errorf("%s %dx%d: カーソルの左 = %q", c.layout, c.w, c.h, got)
		}
		if y := d.m.View().Cursor.Y; y != c.h-1 {
			t.Errorf("%s %dx%d: カーソルの行 = %d（最下行は %d）", c.layout, c.w, c.h, y, c.h-1)
		}
	}
}

// syncBuffer は Program の出力を集める
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// waitFor は out に want が count 回以上出るまで待つ
func waitFor(t *testing.T, out *syncBuffer, want string, count int) {
	t.Helper()
	waitUntil(t, out, fmt.Sprintf("%q が %d 回出る", want, count), func(s string) bool { return strings.Count(s, want) >= count })
}

// waitUntil は out が ok を満たすまで待つ
func waitUntil(t *testing.T, out *syncBuffer, what string, ok func(string) bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if ok(out.String()) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("出力が「%s」にならない:\n%q", what, out.String())
}

var cupRe = regexp.MustCompile(`\x1b\[(\d+);(\d+)H`)

func TestProgramShowsCursorOnlyWhileEditing(t *testing.T) {
	m, _, _, _ := setup(t, 80, 24)
	inR, inW := io.Pipe()
	out := &syncBuffer{}
	p := tea.NewProgram(m, tea.WithInput(inR), tea.WithOutput(out), tea.WithWindowSize(80, 24), tea.WithEnvironment([]string{"TERM=xterm-256color"}))
	done := make(chan error, 1)
	go func() {
		_, err := p.Run()
		done <- err
	}()
	t.Cleanup(func() {
		p.Kill()
		inW.Close()
	})

	const show, hide = "\x1b[?25h", "\x1b[?25l"
	waitFor(t, out, "published_at", 1) // 最初の画面が出た
	if strings.Contains(out.String(), show) {
		t.Fatalf("入力の前にカーソルを出した:\n%q", out.String())
	}
	hides := strings.Count(out.String(), hide)

	io.WriteString(inW, "c")
	waitFor(t, out, show, 1)
	io.WriteString(inW, "あいう")
	waitUntil(t, out, "あいう を描いてカーソルを出す", func(s string) bool {
		i := strings.LastIndex(s, "あいう")
		return i >= 0 && strings.Contains(s[i:], show)
	})
	// カーソルを出す直前の移動は、最下行（24 行目）の「│ あいう」の後ろ（9 桁目。1 始まり）。
	// renderer が移動を短い列に置き換えることもあるので、絶対位置の CUP で出ているときだけ確かめる
	s := out.String()
	before := s[:strings.LastIndex(s, show)]
	if ms := cupRe.FindAllStringSubmatch(before, -1); len(ms) > 0 {
		if last := ms[len(ms)-1]; last[1] != "24" || last[2] != "9" {
			t.Errorf("カーソルを出した位置 = %s 行 %s 桁（24 行 9 桁のはず）", last[1], last[2])
		}
	} else {
		t.Logf("CUP が無いので位置は確かめない: %q", before[max(0, len(before)-80):])
	}

	io.WriteString(inW, "\x1b")
	// Esc は単独の ESC なので、v2 は少し待ってから Esc と決める。入力欄を閉じた画面で、最後にカーソルを隠すまで待つ
	waitUntil(t, out, "Esc の後にカーソルを隠す", func(s string) bool {
		return strings.Count(s, hide) > hides && strings.LastIndex(s, hide) > strings.LastIndex(s, show)
	})

	io.WriteString(inW, "q")
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("q で終わらない")
	}
	// 終わった後のシェルにカーソルの形を残さない: 入力中に付けた形（DECSCUSR）は既定（0）に戻し、
	// alt screen を抜けた後はカーソルを出す
	s = out.String()
	seqs := styleRe.FindAllString(s, -1)
	if len(seqs) < 2 || seqs[len(seqs)-2] != "\x1b[?1049l" || seqs[len(seqs)-1] != show {
		t.Errorf("終了時に alt screen を抜けてカーソルを出していない: %q", seqs)
	}
	if set := strings.LastIndex(s, "\x1b[1 q"); set >= 0 && !strings.Contains(s[set:], "\x1b[0 q") {
		t.Errorf("カーソルの形を既定に戻していない: %q", seqs)
	}
}

// styleRe はカーソルの形（DECSCUSR）・表示・alt screen の列
var styleRe = regexp.MustCompile(`\x1b\[\d* q|\x1b\[\?25[hl]|\x1b\[\?1049[hl]`)
