package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/inari111/hcq/internal/overview"
	"github.com/inari111/hcq/internal/queue"
	"github.com/inari111/hcq/internal/request"
)

// rawItem は item.json を直接書き換える。入口の確かめを通っていない項目（古い項目など）を作る
func rawItem(t *testing.T, st *queue.Store, id string, edit func(*queue.Item)) {
	t.Helper()
	it, _, err := st.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	edit(&it)
	it.Thread, it.Turn = nil, ""
	b, err := json.Marshal(it)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(st.Dir, id, "item.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

const hidden = "\x1b[8mかくし\x1b[0m\x1b]8;;https://example.com\x07\x1bP+q\x1b\\\u202e"

func checkNoHidden(t *testing.T, screen string) {
	t.Helper()
	for _, bad := range []string{"\x1b[8m", "\x1b]8", "\x1bP", "\x07", "\u202e"} {
		if strings.Contains(screen, bad) {
			t.Errorf("画面に %q が残っている", bad)
		}
	}
}

// 画面で見えない文があると、ユーザーは中身を知らずに回答したり、文案を貼ったりする
func TestDetailShowsHiddenTextAndCopiesWhatIsShown(t *testing.T) {
	m, _, st, it := setup(t, 120, 60)
	rawItem(t, st, it.ID, func(it *queue.Item) {
		it.From, it.Title, it.Summary, it.Copy = "acme"+hidden, "題"+hidden, "要約"+hidden, "echo 1"+hidden
		it.Options[1] = queue.Option{Key: "B\x1b", Label: "赤" + hidden}
		it.Links = []string{"https://example.com/" + hidden}
	})
	if err := os.WriteFile(filepath.Join(st.Dir, it.ID, "body.md"), []byte("本文"+hidden), 0o600); err != nil {
		t.Fatal(err)
	}
	m = reload(t, m)
	checkNoHidden(t, m.render())
	if !strings.Contains(m.plain(), "赤[8mかくし") {
		t.Errorf("隠した文が見えない:\n%s", m.plain())
	}

	var copied string
	orig := clipboard
	clipboard = func(s string) error { copied = s; return nil }
	t.Cleanup(func() { clipboard = orig })
	m = step(t, m, runes("y"))
	if copied == "" || !strings.Contains(m.plain(), copied) {
		t.Errorf("コピーした文 %q が画面と違う", copied)
	}

	// 表示で文字を落としても、回答には元のキーを使う。落としたキーを送ると、選択肢が無いと断られる
	m = step(t, reload(t, m), runes("2"))
	if got, _, _ := st.Get(it.ID); got.Answer == nil || got.Answer.Choice != "B\x1b" {
		t.Errorf("回答 = %+v status = %q", got.Answer, m.status)
	}
	checkNoHidden(t, m.status)
}

func TestRequestPaneDropsControlChars(t *testing.T) {
	m, _, _, _ := setup(t, 120, 60)
	m.src, m.focus = &overview.Source{}, paneRequests
	r := overview.RequestView{
		Request:  request.Request{ID: "r1", Org: "acme", Title: "題" + hidden, Summary: "要約" + hidden, State: request.StateWorking, Notes: []request.Note{{Text: "メモ" + hidden}}},
		Items:    []queue.Item{{Title: "項目" + hidden, Status: queue.StatusOpen}},
		Timeline: []overview.Event{{Text: "出来事" + hidden, Who: "a" + hidden, Ref: "b" + hidden}},
	}
	m = step(t, m, boardMsg{org: "acme", board: overview.Board{Requests: []overview.RequestView{r}}})
	if !strings.Contains(m.plain(), "タイムライン") {
		t.Fatalf("依頼の詳細が出ていない:\n%s", m.plain())
	}
	checkNoHidden(t, m.render())
}

// AI が選択肢を直した直後に押したキーを、見ていない中身への回答にしない
func TestAnswerRefusedWhenItemChanged(t *testing.T) {
	m, fs, st, it := setup(t, 120, 40)
	if _, err := st.AgentReply(it.ID, queue.ReplyInput{Message: "直した", Options: []queue.Option{{Key: "A", Label: "新しい案"}, {Key: "B", Label: "移す"}}}); err != nil {
		t.Fatal(err)
	}
	next, cmd := m.Update(runes("1"))
	done := cmd().(doneMsg)
	if got, _, _ := st.Get(it.ID); got.Status != queue.StatusOpen || len(fs.sent) != 0 {
		t.Fatalf("見ていない中身に回答した: %+v", got.Answer)
	}
	if !strings.Contains(done.text, "AI が項目を直した") || !done.reload {
		t.Fatalf("done = %+v", done)
	}
	m = reload(t, step(t, next.(Model), done))
	if !strings.Contains(m.plain(), "新しい案") {
		t.Fatalf("詳細を読み直していない:\n%s", m.plain())
	}
	m = step(t, m, runes("1"))
	if got, _, _ := st.Get(it.ID); got.Status != queue.StatusAnswered {
		t.Fatalf("読み直したあとに回答できない: %q", m.status)
	}
}

// TUI はエージェントと同じ環境変数の付いた環境で動くことがあるが、キーを押すのはユーザー
func TestTUIAnswerIsNotAgent(t *testing.T) {
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("HCQ_FROM", "acme")
	m, fs, st, it := setup(t, 120, 40)
	step(t, m, runes("1"))
	if got, _, _ := st.Get(it.ID); got.Answer == nil || got.Answer.Via != "tui" || strings.Contains(fs.sent[0], "エージェント") {
		t.Fatalf("回答 = %+v 文 = %v", got.Answer, fs.sent)
	}
}

func TestDetailShowsAgentAnswer(t *testing.T) {
	m, _, st, it := setup(t, 120, 40)
	if _, err := st.Answer(it.ID, queue.Answer{Action: "choose", Choice: "A", Via: "cli-agent"}); err != nil {
		t.Fatal(err)
	}
	m.showAll = true
	m = reload(t, m)
	if !strings.Contains(m.plain(), "回答: choose A（エージェントが記録）") {
		t.Fatalf("出どころが無い:\n%s", m.plain())
	}
}
