package queue

import (
	"strings"
	"testing"
)

func validInput() AddInput {
	return AddInput{Type: "decision", Priority: "P1", Area: "blog", From: "acme", Title: "色を決める",
		Options: []Option{{Key: "A", Label: "青"}, {Key: "B", Label: "赤"}}}
}

// 入口で断ると、足したエージェントがその場で気づいて直せる
func TestAddRejectsControlChars(t *testing.T) {
	for name, c := range map[string]struct {
		want string
		set  func(*AddInput)
	}{
		"説明の改行":   {"選択肢 B の説明", func(in *AddInput) { in.Options[1].Label = "赤\n2 行目" }},
		"説明の ESC": {"選択肢 B の説明", func(in *AddInput) { in.Options[1].Label = "赤\x1b[8m" }},
		"説明の並び替え": {"選択肢 B の説明", func(in *AddInput) { in.Options[1].Label = "赤\u202e" }},
		"キー":      {"選択肢のキー", func(in *AddInput) { in.Options[1].Key = "B\x07" }},
		"from":    {"from", func(in *AddInput) { in.From = "acme\nx" }},
		"見出し":     {"見出し", func(in *AddInput) { in.Title = "a\x1b]0;x\x07" }},
		"要約":      {"要約", func(in *AddInput) { in.Summary = "a\x1b[2J" }},
		"本文":      {"本文", func(in *AddInput) { in.Body = "a\x1b[2J" }},
		"コピーする文案": {"コピーする文案", func(in *AddInput) { in.Copy = "a\x1b[2J" }},
	} {
		t.Run(name, func(t *testing.T) {
			s := newTestStore(t)
			in := validInput()
			c.set(&in)
			_, err := s.Add(in)
			if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "使えない文字") {
				t.Fatalf("err = %v", err)
			}
			if items, _ := s.List(Filter{All: true}); len(items) != 0 {
				t.Fatal("断ったのに項目が残っている")
			}
		})
	}
}

func TestAddKeepsNewlinesTabsAndEmoji(t *testing.T) {
	s := newTestStore(t)
	in := validInput()
	in.Title = "1 行目\n2 行目 👨‍👩‍👧"
	in.Options[0].Label = "青 👩🏽‍💻 が̈"
	in.Summary, in.Body, in.Copy = "a\n\tb", "a\r\n\tb", "a\n\tb"
	it, err := s.Add(in)
	if err != nil {
		t.Fatal(err)
	}
	if it.Title != "1 行目 2 行目 👨‍👩‍👧" || it.Copy != in.Copy {
		t.Fatalf("it = %+v", it)
	}
}

func TestAgentReplyRejectsControlChars(t *testing.T) {
	s := newTestStore(t)
	it, err := s.Add(validInput())
	if err != nil {
		t.Fatal(err)
	}
	bad := "a\x1b[8m"
	for name, in := range map[string]ReplyInput{
		"説明":   {Message: "x", Options: []Option{{Key: "A", Label: "a\nb"}, {Key: "B", Label: "b"}}},
		"from": {Message: "x", From: "a\nb"},
		"返事":   {Message: bad},
		"要約":   {Message: "x", Summary: &bad},
		"本文":   {Message: "x", Body: &bad},
	} {
		if _, err := s.AgentReply(it.ID, in); err == nil || !strings.Contains(err.Error(), "使えない文字") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if got, _, _ := s.Get(it.ID); len(got.Thread) != 0 {
		t.Fatalf("断ったのに返事が残っている: %+v", got.Thread)
	}
}

func TestPrintableDoesNotChangeOriginal(t *testing.T) {
	it := Item{Title: "a\x1b[8m\nb", Options: []Option{{Key: "A", Label: "x\x1b"}}, Answer: &Answer{Comment: "c\x1b\nd"},
		Thread: []ThreadEntry{{Text: "e\u202e\nf"}}}
	p := it.Printable()
	if p.Title != "a[8m b" || p.Options[0].Label != "x" || p.Answer.Comment != "c\nd" || p.Thread[0].Text != "e\nf" {
		t.Fatalf("p = %+v", p)
	}
	if it.Options[0].Label != "x\x1b" || it.Answer.Comment != "c\x1b\nd" || it.Thread[0].Text != "e\u202e\nf" {
		t.Fatal("元の項目を書き換えた")
	}
}
