package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"

	"github.com/inari111/hcq/internal/queue"
)

// reload は一覧を読み直して画面に渡す（回答の後に tea が出す loadList の代わり）
func reload(t *testing.T, m Model) Model {
	t.Helper()
	return step(t, m, m.loadList()())
}

func threadLines(t *testing.T, st *queue.Store, id string) int {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(st.Dir, id, "thread.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(b), "\n")
}

func TestReplyKeyOpensInputAndSends(t *testing.T) {
	m, fs, st, it := setup(t, 120, 40)
	m = step(t, m, runes("m"))
	if m.mode != modeReply {
		t.Fatalf("m で入力欄が開かない: mode = %v", m.mode)
	}
	if !strings.Contains(m.plain(), "AI に返すコメント") {
		t.Fatalf("入力欄の見出しが無い:\n%s", m.plain())
	}
	m = step(t, m, runes("B の SQL は？"))
	m = step(t, m, ctrlJ)
	m = step(t, m, runes("手順も"))
	m = step(t, m, enter)

	if m.mode != modeNormal || !strings.Contains(m.status, "AI に返した") {
		t.Fatalf("mode %v status %q", m.mode, m.status)
	}
	if n := threadLines(t, st, it.ID); n != 1 {
		t.Fatalf("thread.jsonl の行数 = %d", n)
	}
	if len(fs.sent) != 1 || !strings.Contains(fs.sent[0], "にコメント") || !strings.Contains(fs.sent[0], "B の SQL は？ 手順も") {
		t.Fatalf("sent = %v", fs.sent)
	}
	if m.drafts[itemKey(it.Org, it.ID)] != "" {
		t.Fatal("送ったのに下書きが残っている")
	}
	got, _, _ := st.Get(it.ID)
	if got.Status != queue.StatusOpen || got.Turn != queue.TurnAgent || got.Thread[0].Text != "B の SQL は？\n手順も" {
		t.Fatalf("保存 = %+v", got)
	}

	// 一覧に残り、AI 対応中の印と件数が出る。詳細にやり取りが出る
	m = reload(t, m)
	v := m.plain()
	for _, want := range []string{"[AI 対応中]", "あなたの番 0 · AI 対応中 1", "やり取り", "あなた  ", "AI 対応中（返事を待っている）", "m AI に返す"} {
		if !strings.Contains(v, want) {
			t.Errorf("画面に %q が無い:\n%s", want, v)
		}
	}
	for _, l := range strings.Split(v, "\n") {
		if lipgloss.Width(l) > 120 {
			t.Fatalf("幅 120 を超える行: %q", l)
		}
	}
}

func TestReplyKeySendsDraftImmediately(t *testing.T) {
	m, fs, st, it := setup(t, 80, 24)
	m = step(t, m, runes("c"))
	m = step(t, m, runes("下書きの文"))
	m = step(t, m, enter)
	m = step(t, m, runes("m"))
	if m.mode != modeNormal || len(fs.sent) != 1 || !strings.Contains(fs.sent[0], "下書きの文") {
		t.Fatalf("mode %v sent %v", m.mode, fs.sent)
	}
	if n := threadLines(t, st, it.ID); n != 1 {
		t.Fatalf("thread.jsonl の行数 = %d", n)
	}
}

func TestReplyEscKeepsDraft(t *testing.T) {
	m, fs, _, it := setup(t, 80, 24)
	m = step(t, m, runes("m"))
	m = step(t, m, runes("途中"))
	m = step(t, m, escKey)
	if len(fs.sent) != 0 || m.drafts[itemKey(it.Org, it.ID)] != "途中" {
		t.Fatalf("sent %v drafts %v", fs.sent, m.drafts)
	}
}

func TestAgentReplyShowsInDetail(t *testing.T) {
	m, _, st, it := setup(t, 120, 40)
	st.Reply(it.ID, "B の SQL は？", "tui")
	summary := "2 本で済む"
	if _, err := st.AgentReply(it.ID, queue.ReplyInput{Message: "2 本。本文に足した", From: "acme", Summary: &summary}); err != nil {
		t.Fatal(err)
	}
	m = reload(t, m)
	v := m.plain()
	for _, want := range []string{"[AI から返事]", "あなたの番 1 · AI 対応中 0", "acme  ", "（要約を直した）", "2 本。本文に足した"} {
		if !strings.Contains(v, want) {
			t.Errorf("画面に %q が無い:\n%s", want, v)
		}
	}
	if strings.Contains(v, "返事を待っている") {
		t.Errorf("返事の後も待っていると出る:\n%s", v)
	}
}
