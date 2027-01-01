package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/inari111/hcq/internal/hc"
	"github.com/inari111/hcq/internal/overview"
	"github.com/inari111/hcq/internal/queue"
	"github.com/inari111/hcq/internal/request"
)

type boardResp struct {
	Cards []struct {
		Kind, Org, ID, Title, Column, Action, Reason string
		ActionLabel                                  string `json:"action_label"`
		RequestID                                    string `json:"request_id"`
		RequestTitle                                 string `json:"request_title"`
		Waiting                                      []struct{ ID string }
		Children                                     []struct {
			Name   string
			Live   bool
			Status string
		}
		Request *struct {
			ID           string
			LinkedItems  []struct{ ID string }      `json:"linked_items"`
			PlanProgress *struct{ Done, Total int } `json:"plan_progress"`
		}
	}
	Progress []struct {
		Org, ID, Title  string
		Answered, Items int
		PlanDone        int    `json:"plan_done"`
		PlanTotal       int    `json:"plan_total"`
		PlanNext        string `json:"plan_next"`
	}
	HiddenDone  int               `json:"hidden_done"`
	ChildErrors map[string]string `json:"child_errors"`
}

func getBoard(t *testing.T, s *Server, m map[string]string, query string) (int, boardResp) {
	t.Helper()
	w := do(s, "GET", "/api/board"+query, "", headers(m))
	var got boardResp
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatalf("%v: %s", err, w.Body)
		}
	}
	return w.Code, got
}

// cardsOf は、カードを「列 種類 org/id」の並びにする（並べた順のまま）
func cardsOf(b boardResp) []string {
	var out []string
	for _, c := range b.Cards {
		out = append(out, c.Column+" "+c.Kind+" "+c.Org+"/"+c.ID)
	}
	return out
}

func TestBoard(t *testing.T) {
	s, f, _, m := setupProgress(t) // acme（キューと依頼の記録）、inari111（キューだけ）、example（依頼の記録だけ）
	planPath := filepath.Join(m["src"], "acme", "blog", "plans", "20261115-move", "move.md")
	os.MkdirAll(filepath.Dir(planPath), 0o700)
	os.WriteFile(planPath, []byte("# 記事 API の移行\n\n## TODO\n\n- [x] 段階 1\n- [ ] 段階 2\n"), 0o600)
	move := addRequest(t, s, "acme", "記事 API の移行", planPath)
	pdf := addRequest(t, s, "acme", "請求書 PDF の文字化け", "")
	st, _ := s.src.Requests("acme")
	if _, err := st.LinkItem(move.ID, m["item"]); err != nil {
		t.Fatal(err)
	}
	other := listItems(t, s, "?org=inari111").Items[0]
	f.Terminals = []hc.Terminal{
		{Address: "t1", Name: "acme-pdf", State: "live", Status: "blocked", Labels: map[string]string{"org": "acme", request.LabelKey: pdf.ID}},
	}

	if w := do(s, "GET", "/api/board", "", nil); w.Code != http.StatusForbidden {
		t.Fatalf("トークンなし: code = %d", w.Code)
	}

	code, got := getBoard(t, s, m, "")
	want := []string{
		// あなたの番は、優先度の高い順（acme の項目は P1、inari111 の項目は P3）
		"your-turn item acme/" + m["item"],
		"your-turn item inari111/" + other.ID,
		"check request acme/" + pdf.ID,
	}
	if code != http.StatusOK || !slices.Equal(cardsOf(got), want) || len(got.ChildErrors) != 0 {
		t.Fatalf("all: code = %d\n got  %v errors = %v\n want %v", code, cardsOf(got), got.ChildErrors, want)
	}
	c := got.Cards[0]
	if c.RequestID != move.ID || c.RequestTitle != "記事 API の移行" || c.Request != nil {
		t.Fatalf("依頼に紐づいた項目: %+v", c)
	}
	c = got.Cards[2]
	if c.Action != overview.ActionAnswerChild || c.ActionLabel == "" || c.Reason == "" || len(c.Children) != 1 ||
		c.Children[0].Name != "acme-pdf" || !c.Children[0].Live || c.Children[0].Status != "blocked" {
		t.Fatalf("子が blocked の依頼: %+v", c)
	}

	// org で絞る。綴りの大文字小文字は、一覧に載る org の綴りに直す
	if code, got := getBoard(t, s, m, "?org=ACME"); code != http.StatusOK || len(got.Cards) != 2 || got.Cards[0].Org != "acme" || got.Cards[1].Org != "acme" {
		t.Fatalf("org=ACME: code = %d got = %v", code, cardsOf(got))
	}
	// キューだけの org と、依頼の記録だけの org
	if code, got := getBoard(t, s, m, "?org=inari111"); code != http.StatusOK || !slices.Equal(cardsOf(got), []string{"your-turn item inari111/" + other.ID}) {
		t.Fatalf("org=inari111: code = %d got = %v", code, cardsOf(got))
	}
	if code, got := getBoard(t, s, m, "?org=example"); code != http.StatusOK || got.Cards == nil || len(got.Cards) != 0 {
		t.Fatalf("org=example: code = %d got = %+v", code, got)
	}
	// 一覧に載らない org
	if code, _ := getBoard(t, s, m, "?org=nope"); code != http.StatusNotFound {
		t.Fatalf("org=nope: code = %d", code)
	}

	// 子を読めないときは、読めなかった org を返し、子で決まる列（要確認）にしない
	f.Err = errors.New("hc が無い")
	code, got = getBoard(t, s, m, "?org=acme")
	if code != http.StatusOK || got.ChildErrors["acme"] != "hc が無い" || !slices.Contains(cardsOf(got), "working request acme/"+pdf.ID) {
		t.Fatalf("hc が無い: code = %d got = %v errors = %v", code, cardsOf(got), got.ChildErrors)
	}

	// 進行中とプランの出どころが無いとき
	s.src = nil
	if code, _ := getBoard(t, s, m, ""); code != http.StatusNotFound {
		t.Fatalf("出どころなし: code = %d", code)
	}
}

// 進み具合は、答えた項目の数と、計画の済んだ TODO の数を分けて出す。答えた数だけでは、作業がどこまで進んだかが分からない
func TestBoardProgressShowsAnsweredAndPlan(t *testing.T) {
	s, _, _, m := setupProgress(t)
	planPath := filepath.Join(m["src"], "acme", "blog", "plans", "20261115-move", "move.md")
	os.MkdirAll(filepath.Dir(planPath), 0o700)
	os.WriteFile(planPath, []byte("# 記事 API の移行\n\n## TODO\n\n- [x] 段階 1\n- [ ] 段階 2\n- [ ] 段階 3\n"), 0o600)
	move := addRequest(t, s, "acme", "記事 API の移行", planPath)
	addRequest(t, s, "acme", "プランも項目も無い依頼", "")
	closed := addRequest(t, s, "acme", "閉じた依頼", "")
	reqs, _ := s.src.Requests("acme")
	if _, err := reqs.Set(closed.ID, request.SetInput{State: request.StateDone}); err != nil {
		t.Fatal(err)
	}
	st, err := s.svc.Queues.Store("acme")
	if err != nil {
		t.Fatal(err)
	}
	seen, err := st.Add(queue.AddInput{Type: "fyi", Priority: "P3", Area: "blog", From: "acme", Title: "読んだ知らせ"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Answer(seen.ID, queue.Answer{Action: "ack", Via: "web"}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{m["item"], seen.ID} {
		if _, err := reqs.LinkItem(move.ID, id); err != nil {
			t.Fatal(err)
		}
	}
	_, got := getBoard(t, s, m, "?org=acme")
	if len(got.Progress) != 2 {
		t.Fatalf("終わっていない依頼だけを出す: %+v", got.Progress)
	}
	for _, p := range got.Progress {
		switch p.Title {
		case "記事 API の移行":
			if p.ID != move.ID || p.Org != "acme" || p.Answered != 1 || p.Items != 2 || p.PlanDone != 1 || p.PlanTotal != 3 || p.PlanNext != "段階 2" {
				t.Errorf("プランと項目のある依頼: %+v", p)
			}
		case "プランも項目も無い依頼":
			if p.Answered != 0 || p.Items != 0 || p.PlanDone != 0 || p.PlanTotal != 0 || p.PlanNext != "" {
				t.Errorf("プランも項目も無い依頼: %+v", p)
			}
		default:
			t.Errorf("余分な依頼: %+v", p)
		}
	}
}
