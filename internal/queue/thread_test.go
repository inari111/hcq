package queue

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTurnOf(t *testing.T) {
	user := ThreadEntry{Role: RoleUser}
	agent := ThreadEntry{Role: RoleAgent}
	cases := []struct {
		status string
		th     []ThreadEntry
		want   string
	}{
		{StatusOpen, nil, TurnUser},
		{StatusOpen, []ThreadEntry{user}, TurnAgent},
		{StatusOpen, []ThreadEntry{user, agent}, TurnUser},
		{StatusOpen, []ThreadEntry{user, agent, user}, TurnAgent},
		{StatusAnswered, []ThreadEntry{user}, ""},
		{StatusClosed, nil, ""},
	}
	for _, c := range cases {
		if got := turnOf(c.status, c.th); got != c.want {
			t.Errorf("turnOf(%s, %d 件) = %q, want %q", c.status, len(c.th), got, c.want)
		}
	}
}

func TestReplyKeepsItemOpenAndMovesTurn(t *testing.T) {
	s := newTestStore(t)
	it, _ := s.Add(decisionInput())
	if it.Turn != "" {
		// Add の返り値は読み直していないので Turn は空のまま。読むと user になる
		t.Fatalf("Add の Turn = %q", it.Turn)
	}
	got, _, _ := s.Get(it.ID)
	if got.Turn != TurnUser {
		t.Fatalf("作った直後の Turn = %q", got.Turn)
	}

	got, err := s.Reply(it.ID, "  B だと SQL は何本？\n2 行目  ", "tui")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusOpen || got.Turn != TurnAgent || got.Delivery.State != DeliveryPending {
		t.Fatalf("Reply 後 = status %s turn %s delivery %+v", got.Status, got.Turn, got.Delivery)
	}
	if len(got.Thread) != 1 || got.Thread[0].Text != "B だと SQL は何本？\n2 行目" || got.Thread[0].Via != "tui" {
		t.Fatalf("thread = %+v", got.Thread)
	}

	// 読み直しても同じ。item.json にはやり取りとボールを書かない
	again, _, err := s.Get(it.ID)
	if err != nil || again.Turn != TurnAgent || len(again.Thread) != 1 {
		t.Fatalf("読み直し = %+v err %v", again, err)
	}
	raw, _ := os.ReadFile(filepath.Join(s.Dir, it.ID, "item.json"))
	var m map[string]any
	json.Unmarshal(raw, &m)
	if _, ok := m["thread"]; ok {
		t.Fatalf("item.json に thread が書かれた: %s", raw)
	}
	if _, ok := m["turn"]; ok {
		t.Fatalf("item.json に turn が書かれた: %s", raw)
	}
	lines, _ := os.ReadFile(filepath.Join(s.Dir, it.ID, threadFile))
	if strings.Count(string(lines), "\n") != 1 {
		t.Fatalf("thread.jsonl = %q", lines)
	}
}

func TestReplyValidates(t *testing.T) {
	s := newTestStore(t)
	it, _ := s.Add(decisionInput())
	if _, err := s.Reply(it.ID, "  \n ", "tui"); err == nil {
		t.Fatal("空のコメントが通った")
	}
	if _, err := s.Answer(it.ID, Answer{Action: "choose", Choice: "A"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reply(it.ID, "まだある", "tui"); !errors.Is(err, ErrAlreadyAnswered) {
		t.Fatalf("回答済みへの Reply の err = %v", err)
	}
	if _, err := s.AgentReply(it.ID, ReplyInput{Message: "返事"}); !errors.Is(err, ErrAlreadyAnswered) {
		t.Fatalf("回答済みへの AgentReply の err = %v", err)
	}
}

func TestNoTargetReply(t *testing.T) {
	s := newTestStore(t)
	in := decisionInput()
	in.From = ""
	it, _ := s.Add(in)
	got, err := s.Reply(it.ID, "残すだけ", "cli")
	if err != nil || got.Delivery.State != DeliveryNoTarget {
		t.Fatalf("got %+v err %v", got.Delivery, err)
	}
}

func TestAgentReplyUpdatesItem(t *testing.T) {
	s := newTestStore(t)
	it, _ := s.Add(decisionInput())
	if _, err := s.Reply(it.ID, "B の SQL は？", "tui"); err != nil {
		t.Fatal(err)
	}
	ev := filepath.Join(t.TempDir(), "plan.md")
	os.WriteFile(ev, []byte("x"), 0o600)
	summary := "2 本で済む。\nB を推奨に変えた"
	body := "新しい本文"
	got, err := s.AgentReply(it.ID, ReplyInput{
		Message: "2 本。手順を本文に足した", From: "acme",
		Summary: &summary, Recommend: "B", Body: &body, EvidenceFiles: []string{ev, ev},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Turn != TurnUser || got.Delivery != nil {
		t.Fatalf("turn %s delivery %+v", got.Turn, got.Delivery)
	}
	if got.Summary != summary || got.Options[0].Recommended || !got.Options[1].Recommended {
		t.Fatalf("summary / 推奨が変わっていない: %+v", got)
	}
	last := got.Thread[len(got.Thread)-1]
	if last.Role != RoleAgent || last.From != "acme" || strings.Join(last.Changed, ",") != "summary,recommend,evidence,body" {
		t.Fatalf("最後の発言 = %+v", last)
	}
	_, gotBody, _ := s.Get(it.ID)
	if gotBody != body {
		t.Fatalf("本文 = %q", gotBody)
	}
	if strings.Join(got.Evidence, ",") != "plan.md,plan-2.md" {
		t.Fatalf("証跡 = %v", got.Evidence)
	}
	// もう一度足しても名前が重ならない
	got, err = s.AgentReply(it.ID, ReplyInput{Message: "もう 1 つ", EvidenceFiles: []string{ev}})
	if err != nil || strings.Join(got.Evidence, ",") != "plan.md,plan-2.md,plan-3.md" {
		t.Fatalf("証跡 = %v err %v", got.Evidence, err)
	}
}

func TestAgentReplyReplacesOptions(t *testing.T) {
	s := newTestStore(t)
	it, _ := s.Add(decisionInput())
	got, err := s.AgentReply(it.ID, ReplyInput{Message: "選択肢を直した", Options: []Option{{Key: "A", Label: "a"}, {Key: "C", Label: "c"}}, Recommend: "C"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Options) != 2 || got.Options[1].Key != "C" || !got.Options[1].Recommended || got.Options[0].Recommended {
		t.Fatalf("options = %+v", got.Options)
	}
	if _, err := s.AgentReply(it.ID, ReplyInput{Message: "x", Options: []Option{{Key: "A", Label: "a"}}}); err == nil {
		t.Fatal("decision の選択肢 1 つが通った")
	}
	if _, err := s.AgentReply(it.ID, ReplyInput{Message: "x", Recommend: "Z"}); err == nil {
		t.Fatal("無い推奨が通った")
	}
	if _, err := s.AgentReply(it.ID, ReplyInput{Message: " "}); err == nil {
		t.Fatal("空の返事が通った")
	}
}

func TestAnswerWhileAgentTurn(t *testing.T) {
	s := newTestStore(t)
	it, _ := s.Add(decisionInput())
	s.Reply(it.ID, "考え直して", "tui")
	got, err := s.Answer(it.ID, Answer{Action: "choose", Choice: "A"})
	if err != nil {
		t.Fatalf("AI の番でも回答できるはず: %v", err)
	}
	if got.Status != StatusAnswered || got.Turn != "" || len(got.Thread) != 1 {
		t.Fatalf("got %+v", got)
	}
}

func TestListTurnFilterAndOrder(t *testing.T) {
	s := newTestStore(t)
	p0 := decisionInput()
	p0.Priority = "P0"
	a, _ := s.Add(p0)
	b, _ := s.Add(decisionInput())
	s.Reply(a.ID, "返す", "tui") // P0 だが AI の番なので後ろに回る

	items, _ := s.List(Filter{})
	if len(items) != 2 || items[0].ID != b.ID || items[1].ID != a.ID {
		t.Fatalf("並び = %v", ids(items))
	}
	agent, _ := s.List(Filter{Turn: TurnAgent})
	if len(agent) != 1 || agent[0].ID != a.ID {
		t.Fatalf("--turn agent = %v", ids(agent))
	}
	user, _ := s.List(Filter{Turn: TurnUser})
	if len(user) != 1 || user[0].ID != b.ID {
		t.Fatalf("--turn user = %v", ids(user))
	}
}

func TestOldItemWithoutThreadReads(t *testing.T) {
	s := newTestStore(t)
	dir := filepath.Join(s.Dir, "20261101-0900-blog-01")
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "item.json"), []byte(`{"id":"20261101-0900-blog-01","type":"fyi","priority":"P3","area":"blog","from":"acme","title":"古い","status":"open","created_at":"2026-11-01T09:00:00Z"}`), 0o600)
	items, err := s.List(Filter{})
	if err != nil || len(items) != 1 || items[0].Turn != TurnUser || items[0].Thread != nil {
		t.Fatalf("items %+v err %v", items, err)
	}
}

func ids(items []Item) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.ID)
	}
	return out
}

// やり取りの追記の途中で落ち、最後の行が途中で切れていても、その項目と一覧は読める。
// 次の発言は新しい行に書き、切れた行に続けて書いて一緒に壊さない
func TestTornThreadLineKeepsItemReadable(t *testing.T) {
	s := newTestStore(t)
	it, _ := s.Add(decisionInput())
	if _, err := s.Reply(it.ID, "B の SQL は？", "tui"); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(s.Dir, it.ID, threadFile), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(`{"role":"agent","te`)
	f.Close()

	if items, err := s.List(Filter{}); err != nil || len(items) != 1 {
		t.Fatalf("items = %d err = %v", len(items), err)
	}
	if _, err := s.AgentReply(it.ID, ReplyInput{Message: "2 本"}); err != nil {
		t.Fatal(err)
	}
	got, _, err := s.Get(it.ID)
	if err != nil || len(got.Thread) != 2 || got.Thread[1].Text != "2 本" || got.Turn != TurnUser {
		t.Fatalf("thread = %+v err = %v", got.Thread, err)
	}
}

// 打ち返した項目を後回しにしても、司令塔が返事をしていない打ち返しを拾う --turn agent には出す。
// AI が返事をしたら後回しを解き、ユーザーの一覧に戻す。戻さないと、返事に気づくのが最大 1 時間遅れる
func TestSnoozeDoesNotHideTurnFromCommander(t *testing.T) {
	s := newTestStore(t)
	it, _ := s.Add(decisionInput())
	if _, err := s.Reply(it.ID, "B の SQL は？", "tui"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Snooze(it.ID, s.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if items, err := s.List(Filter{Turn: TurnAgent}); err != nil || len(items) != 1 {
		t.Fatalf("--turn agent = %d err = %v", len(items), err)
	}

	if _, err := s.AgentReply(it.ID, ReplyInput{Message: "2 本"}); err != nil {
		t.Fatal(err)
	}
	if items, err := s.List(Filter{}); err != nil || len(items) != 1 || items[0].SnoozeUntil != nil {
		t.Fatalf("返事の後の一覧 = %+v err = %v", items, err)
	}
}

// item.json を書けなかった操作は、回答の記録にもやり取りにも残さない。追記を先にすると、通らなかった回答が記録に、
// 配達の印の無い打ち返しや、直っていない項目への「直した」がやり取りに残る
func TestFailedItemWriteLeavesNoAppendedRecord(t *testing.T) {
	s := newTestStore(t)
	it, _ := s.Add(decisionInput())
	dir := filepath.Join(s.Dir, it.ID)
	// 項目のディレクトリを読み取り専用にし、item.json の書き換え（一時ファイルを作る）だけを失敗させる
	for _, name := range []string{".lock", threadFile} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })

	if _, err := s.Answer(it.ID, Answer{Action: "choose", Choice: "A"}); err == nil {
		t.Fatal("回答が通った")
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "decisions.jsonl")); !errors.Is(err, os.ErrNotExist) {
		t.Error("通らなかった回答が記録に残った")
	}
	if _, err := s.Reply(it.ID, "B の SQL は？", "tui"); err == nil {
		t.Fatal("打ち返しが通った")
	}
	if _, err := s.AgentReply(it.ID, ReplyInput{Message: "推奨を A にした", Recommend: "A"}); err == nil {
		t.Fatal("返事が通った")
	}
	if got, _, _ := s.Get(it.ID); len(got.Thread) != 0 {
		t.Errorf("通らなかった発言がやり取りに残った: %+v", got.Thread)
	}
}
