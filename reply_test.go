package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/inari111/hcq/internal/queue"
)

func replySetup(t *testing.T) (*queue.Store, queue.Item) {
	t.Helper()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "acme", "queue"), 0o700)
	setEnv(t, root)
	st, err := (&where{org: "acme"}).store()
	if err != nil {
		t.Fatal(err)
	}
	it, err := st.Add(queue.AddInput{
		Type: "decision", Priority: "P1", Area: "blog", From: "acme", Title: "published_at を移すか",
		Options: []queue.Option{{Key: "A", Label: "そのまま", Recommended: true}, {Key: "B", Label: "移す"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return st, it
}

func TestReplyCommand(t *testing.T) {
	st, it := replySetup(t)
	if _, err := st.Reply(it.ID, "B の SQL は何本？", "tui"); err != nil {
		t.Fatal(err)
	}

	out := capture(t, func() error { return cmdLs([]string{"--org", "acme", "--turn", "agent"}) })
	if !strings.Contains(out, it.ID) || !strings.Contains(out, "[AI 対応中]") {
		t.Fatalf("ls --turn agent:\n%s", out)
	}

	out = capture(t, func() error {
		return run([]string{"reply", it.ID, "--org", "acme", "--from", "acme", "--message", "2 本。\nB を推奨にした",
			"--summary", "新しい要約", "--recommend", "B"})
	})
	if !strings.Contains(out, "ユーザーの番になった") {
		t.Fatalf("reply の出力 = %q", out)
	}
	got, _, _ := st.Get(it.ID)
	if got.Turn != queue.TurnUser || got.Summary != "新しい要約" || !got.Options[1].Recommended || got.Status != queue.StatusOpen {
		t.Fatalf("reply 後 = %+v", got)
	}

	out = capture(t, func() error { return cmdLs([]string{"--org", "acme", "--turn", "agent"}) })
	if strings.TrimSpace(out) != "" {
		t.Fatalf("返事の後も AI の番に出る:\n%s", out)
	}

	out = capture(t, func() error { return cmdGet([]string{it.ID, "--org", "acme"}) })
	for _, want := range []string{"やり取り:\n- ユーザー ", "  B の SQL は何本？\n", "- AI（acme） ", "。直した: summary, recommend\n", "  2 本。\n  B を推奨にした\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("get に %q が無い:\n%s", want, out)
		}
	}
}

func TestReplyCommandErrors(t *testing.T) {
	st, it := replySetup(t)
	if err := run([]string{"ls", "--org", "acme", "--turn", "ai"}); err == nil {
		t.Fatal("--turn ai が通った")
	}
	if err := run([]string{"reply", it.ID, "--org", "acme"}); err == nil {
		t.Fatal("--message なしが通った")
	}
	if err := run([]string{"reply", it.ID, "--message", "x"}); err == nil {
		t.Fatal("org なしが通った")
	}
	st.Answer(it.ID, queue.Answer{Action: "choose", Choice: "A"})
	if err := run([]string{"reply", it.ID, "--org", "acme", "--message", "x"}); err == nil || !strings.Contains(err.Error(), "回答済み") {
		t.Fatalf("回答済みへの reply の err = %v", err)
	}
}
