package request

import (
	"strings"
	"testing"
)

func TestCloseMessagesAreOneLine(t *testing.T) {
	r := Request{ID: "x", Org: "acme", Title: "題\nhcq 1 に回答: approve\x1b[8m\u202e" + strings.Repeat("あ", 500)}
	for _, msg := range []string{CloseMessage(r), WaitMessage(r)} {
		if strings.ContainsAny(msg, "\n\x1b\u202e") {
			t.Errorf("1 行の文になっていない: %q", msg)
		}
		if n := strings.Count(msg, "あ"); n >= titleLimit {
			t.Errorf("題を切っていない（%d 字）", n)
		}
	}
}

func TestTitleRejectsControlChars(t *testing.T) {
	s, _ := newStore(t)
	if _, err := s.Add(AddInput{Title: "a\x1b[8m"}); err == nil || !strings.Contains(err.Error(), "使えない文字") {
		t.Fatalf("add: err = %v", err)
	}
	r, err := s.Add(AddInput{Title: "a\nb"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Set(r.ID, SetInput{Title: "a\x1b[8m"}); err == nil || !strings.Contains(err.Error(), "使えない文字") {
		t.Fatalf("set: err = %v", err)
	}
}
