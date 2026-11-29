package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/inari111/hcq/internal/hc"
	"github.com/inari111/hcq/internal/overview"
	"github.com/inari111/hcq/internal/plan"
	"github.com/inari111/hcq/internal/queue"
	"github.com/inari111/hcq/internal/request"
)

type recSender struct {
	err  error
	sent []string
}

func (r *recSender) Send(_ context.Context, to, msg string) error {
	r.sent = append(r.sent, to+": "+msg)
	return r.err
}

// setupProgress は setup の acme・inari111（どちらも queue）に、acme の requests と、
// requests だけの example を足し、進行中とプランの出どころを持たせる
func setupProgress(t *testing.T) (*Server, *hc.Fake, *recSender, map[string]string) {
	t.Helper()
	s, it, _ := setup(t)
	root := s.svc.Queues.Root
	for _, d := range []string{"acme/requests", "example/requests"} {
		os.MkdirAll(filepath.Join(root, d), 0o700)
	}
	src := t.TempDir()
	f, snd := &hc.Fake{}, &recSender{}
	s.WithSource(&overview.Source{Queues: s.svc.Queues, Plans: &plan.Scanner{Src: src, Root: root}, HC: f, Sender: snd})
	// hdr-token はトークン、item は acme の項目の id、src は HCQ_SRC にあたるディレクトリ
	return s, f, snd, map[string]string{"hdr-token": s.Token(), "item": it.ID, "src": src}
}

func headers(m map[string]string) map[string]string {
	return map[string]string{"X-Hcq-Token": m["hdr-token"], "Origin": "http://127.0.0.1:8765"}
}

func addRequest(t *testing.T, s *Server, org, title, planPath string) request.Request {
	t.Helper()
	st, err := s.src.Requests(org)
	if err != nil {
		t.Fatal(err)
	}
	r, err := st.Add(request.AddInput{Title: title, Plan: planPath})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

type requestsResp struct {
	Requests []struct {
		ID, Org, Title, State, View string
		ViewLabel                   string `json:"view_label"`
		UserTurn                    int    `json:"user_turn"`
		Children                    []hc.Terminal
		LinkedItems                 []queue.Item `json:"linked_items"`
		PlanProgress                *struct {
			Name        string
			Done, Total int
			Next        string
			Missing     bool
		} `json:"plan_progress"`
		Delivery *request.Delivery
		Timeline []overview.Event
	}
	Unlinked []hc.Terminal
	HCError  string `json:"hc_error"`
	Enabled  bool
}

func getRequests(t *testing.T, s *Server, m map[string]string, query string) (int, requestsResp) {
	t.Helper()
	w := do(s, "GET", "/api/requests"+query, "", headers(m))
	var got requestsResp
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatalf("%v: %s", err, w.Body)
		}
	}
	return w.Code, got
}

func TestListRequests(t *testing.T) {
	s, f, _, m := setupProgress(t)
	planPath := filepath.Join(m["src"], "acme", "blog", "plans", "20261115-move", "move.md")
	os.MkdirAll(filepath.Dir(planPath), 0o700)
	os.WriteFile(planPath, []byte("# 記事 API の移行\n\n## TODO\n\n- [x] 段階 1\n- [ ] 段階 2 両方に書く\n"), 0o600)
	r := addRequest(t, s, "acme", "記事 API の移行", planPath)
	addRequest(t, s, "example", "別の org の依頼", filepath.Join(m["src"], "nope.md"))
	st, _ := s.src.Requests("acme")
	if _, err := st.LinkItem(r.ID, m["item"]); err != nil {
		t.Fatal(err)
	}
	f.Terminals = []hc.Terminal{
		{Address: "t1", Name: "acme-migrate", State: "live", Status: "working", Labels: map[string]string{"org": "acme", request.LabelKey: r.ID}},
		{Address: "t2", Name: "acme-forgot", State: "live", Status: "done", Labels: map[string]string{"org": "acme"}, Title: "付け忘れ"},
	}

	code, got := getRequests(t, s, m, "?org=acme")
	if code != http.StatusOK || !got.Enabled || len(got.Requests) != 1 || got.HCError != "" {
		t.Fatalf("code = %d got = %+v", code, got)
	}
	v := got.Requests[0]
	if v.View != request.ViewYourTurn || v.ViewLabel != "あなたの番" || v.UserTurn != 1 || len(v.LinkedItems) != 1 ||
		v.LinkedItems[0].ID != m["item"] || len(v.Children) != 1 || v.Children[0].Name != "acme-migrate" {
		t.Fatalf("view = %+v", v)
	}
	if p := v.PlanProgress; p == nil || p.Name != "記事 API の移行" || p.Done != 1 || p.Total != 2 || p.Next != "段階 2 両方に書く" {
		t.Fatalf("plan = %+v", v.PlanProgress)
	}
	// タイムラインは新しい順に、依頼の作成と紐づいた項目を出す（子は status_ms が無いので出ない）
	if tl := v.Timeline; len(tl) != 2 || tl[0].Kind != overview.EventCreated || tl[1].Kind != overview.EventItem || tl[1].Item != m["item"] {
		t.Fatalf("timeline = %+v", v.Timeline)
	}
	if len(got.Unlinked) != 1 || got.Unlinked[0].Title != "付け忘れ" {
		t.Fatalf("unlinked = %+v", got.Unlinked)
	}

	// all は requests がある全 org。消えたプランは missing で出す
	code, got = getRequests(t, s, m, "")
	if code != http.StatusOK || len(got.Requests) != 2 || got.Requests[1].Org != "example" ||
		got.Requests[1].PlanProgress == nil || !got.Requests[1].PlanProgress.Missing {
		t.Fatalf("all: code = %d got = %+v", code, got)
	}

	// requests の無い org（キューだけ）は enabled=false の空。どちらも無い org は 404
	if len(got.Requests[1].Timeline) != 1 {
		t.Fatalf("example の timeline = %+v", got.Requests[1].Timeline)
	}

	code, got = getRequests(t, s, m, "?org=inari111")
	if code != http.StatusOK || got.Enabled || len(got.Requests) != 0 {
		t.Fatalf("inari111: code = %d got = %+v", code, got)
	}
	if code, _ := getRequests(t, s, m, "?org=nope"); code != http.StatusNotFound {
		t.Fatalf("nope: code = %d", code)
	}

	// hc から読めなくても依頼は出す
	f.Err = errors.New("hc が無い")
	code, got = getRequests(t, s, m, "?org=acme")
	if code != http.StatusOK || len(got.Requests) != 1 || got.HCError != "hc が無い" {
		t.Fatalf("hc なし: code = %d got = %+v", code, got)
	}
}

func TestCloseRequestAPI(t *testing.T) {
	s, _, snd, m := setupProgress(t)
	r := addRequest(t, s, "acme", "記事 API の移行", "")
	path := "/api/orgs/acme/requests/" + r.ID

	// トークンと Origin を確かめる
	if w := do(s, "POST", path+"/close", "", map[string]string{"X-Hcq-Token": m["hdr-token"]}); w.Code != http.StatusForbidden {
		t.Fatalf("Origin なし code = %d", w.Code)
	}
	if w := do(s, "POST", path+"/close", "", map[string]string{"Origin": "http://127.0.0.1:8765"}); w.Code != http.StatusForbidden {
		t.Fatalf("トークンなし code = %d", w.Code)
	}
	if len(snd.sent) != 0 {
		t.Fatal("断ったのに送った")
	}

	snd.err = errors.New("hc send が exit 3 で終わった: not_found")
	w := do(s, "POST", path+"/close", "", headers(m))
	var got request.Request
	json.Unmarshal(w.Body.Bytes(), &got)
	if w.Code != http.StatusOK || got.State != request.StateDone || !got.Undelivered() {
		t.Fatalf("close: code = %d body = %s", w.Code, w.Body)
	}
	if len(snd.sent) != 1 || !strings.HasPrefix(snd.sent[0], "acme: hcq 依頼 "+r.ID+"（記事 API の移行）をユーザーが閉じた") {
		t.Fatalf("sent = %q", snd.sent)
	}
	// 2 回目は 409
	if w := do(s, "POST", path+"/close", "", headers(m)); w.Code != http.StatusConflict {
		t.Fatalf("2 回目 code = %d", w.Code)
	}
	// 未配達のあいだは、d で送り直せるよう既定の一覧にも出す
	if _, l := getRequests(t, s, m, "?org=acme"); len(l.Requests) != 1 || l.Requests[0].Delivery == nil || l.Requests[0].Delivery.State != request.DeliveryUndelivered {
		t.Fatalf("未配達の依頼が既定の一覧に無い: %+v", l)
	}
	// 送り直しも Origin を確かめる
	if w := do(s, "POST", path+"/redeliver", "", map[string]string{"X-Hcq-Token": m["hdr-token"]}); w.Code != http.StatusForbidden || len(snd.sent) != 1 {
		t.Fatalf("Origin なしの redeliver code = %d sent = %d", w.Code, len(snd.sent))
	}
	// 送り直す
	snd.err = nil
	w = do(s, "POST", path+"/redeliver", "", headers(m))
	json.Unmarshal(w.Body.Bytes(), &got)
	if w.Code != http.StatusOK || got.Undelivered() || len(snd.sent) != 2 {
		t.Fatalf("redeliver: code = %d body = %s", w.Code, w.Body)
	}
	// 閉じた依頼は既定の一覧から消え、all=1 で出る
	if _, l := getRequests(t, s, m, "?org=acme"); len(l.Requests) != 0 {
		t.Fatalf("ls = %+v", l)
	}
	if _, l := getRequests(t, s, m, "?org=acme&all=1"); len(l.Requests) != 1 || l.Requests[0].Delivery.State != request.DeliveryDelivered {
		t.Fatalf("ls all = %+v", l)
	}

	// 閉じていない依頼の送り直しは 409、無い依頼・requests の無い org は 404
	open := addRequest(t, s, "acme", "別の依頼", "")
	cases := []struct {
		path string
		code int
	}{
		{"/api/orgs/acme/requests/" + open.ID + "/redeliver", http.StatusConflict},
		{"/api/orgs/acme/requests/20261115-0000-01/close", http.StatusNotFound},
		{"/api/orgs/inari111/requests/" + open.ID + "/close", http.StatusNotFound},
		{"/api/orgs/acme/requests/..%2Fx/close", http.StatusBadRequest},
	}
	for _, c := range cases {
		if w := do(s, "POST", c.path, "", headers(m)); w.Code != c.code {
			t.Errorf("%s: code = %d, want %d (%s)", c.path, w.Code, c.code, w.Body)
		}
	}
}

func TestListPlans(t *testing.T) {
	s, _, _, m := setupProgress(t)
	md := func(org, folder, body string) {
		p := filepath.Join(m["src"], org, "api", "plans", folder, folder+".md")
		os.MkdirAll(filepath.Dir(p), 0o700)
		os.WriteFile(p, []byte(body), 0o600)
	}
	md("Acme", "20261115-move", "# 移行\n\n状態: 実装中\n\n## TODO\n\n- [x] 段階 1\n- [ ] 段階 2\n")
	md("inari111", "20261101-old", "# 古い\n\n## TODO\n\n- [x] 済み\n")

	get := func(q string) (int, []planView) {
		w := do(s, "GET", "/api/plans"+q, "", headers(m))
		var got struct{ Plans []planView }
		json.Unmarshal(w.Body.Bytes(), &got)
		return w.Code, got.Plans
	}
	code, ps := get("")
	if code != http.StatusOK || len(ps) != 1 || ps[0].Org != "acme" || ps[0].Name != "移行" || ps[0].Done != 1 ||
		ps[0].Total != 2 || ps[0].Next != "段階 2" || ps[0].State != "実装中" || len(ps[0].Todos) != 2 {
		t.Fatalf("code = %d plans = %+v", code, ps)
	}
	if _, ps := get("?all=1"); len(ps) != 2 {
		t.Fatalf("all = %+v", ps)
	}
	if _, ps := get("?org=inari111&all=1"); len(ps) != 1 || !ps[0].Finished {
		t.Fatalf("inari111 = %+v", ps)
	}
	if code, ps := get("?org=example"); code != http.StatusOK || len(ps) != 0 {
		t.Fatalf("example: code = %d plans = %+v", code, ps)
	}
	if code, _ := get("?org=nope"); code != http.StatusNotFound {
		t.Fatalf("nope: code = %d", code)
	}
	if w := do(s, "GET", "/api/requests", "", nil); w.Code != http.StatusForbidden {
		t.Fatalf("/api/requests トークンなし code = %d", w.Code)
	}
	if w := do(s, "GET", "/api/plans", "", nil); w.Code != http.StatusForbidden {
		t.Fatalf("トークンなし code = %d", w.Code)
	}
}

func TestProgressWithoutSource(t *testing.T) {
	s, _, _ := setup(t)
	hdr := map[string]string{"X-Hcq-Token": s.Token(), "Origin": "http://127.0.0.1:8765"}
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/requests"},
		{"GET", "/api/plans"},
		{"POST", "/api/orgs/acme/requests/20261115-0000-01/close"},
	} {
		if w := do(s, c.method, c.path, "", hdr); w.Code != http.StatusNotFound {
			t.Errorf("%s %s: code = %d", c.method, c.path, w.Code)
		}
	}
}

func TestListItemsHasQueueOrgs(t *testing.T) {
	s, _, _, m := setupProgress(t)
	w := do(s, "GET", "/api/items?org=example", "", headers(m))
	var got struct {
		Items     []queue.Item
		Orgs      []string
		QueueOrgs []string `json:"queue_orgs"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK {
		t.Fatalf("code = %d body = %s", w.Code, w.Body)
	}
	if len(got.Items) != 0 || strings.Join(got.Orgs, ",") != "acme,example,inari111" || strings.Join(got.QueueOrgs, ",") != "acme,inari111" {
		t.Fatalf("got = %+v", got)
	}
}

// ?org= は大文字小文字を無視して org のディレクトリ名に当てる。キューだけ通って
// 進行中とプランが「キューが無い」になったり、項目の org が URL の綴りになったりしない
func TestScopeOrgIgnoresCase(t *testing.T) {
	s, _, _, m := setupProgress(t)
	hdr := headers(m)
	w := do(s, "GET", "/api/items?org=ACME", "", hdr)
	var list struct {
		Items []queue.Item `json:"items"`
	}
	json.Unmarshal(w.Body.Bytes(), &list)
	if w.Code != http.StatusOK || len(list.Items) != 1 || list.Items[0].Org != "acme" {
		t.Fatalf("items code = %d body = %s", w.Code, w.Body)
	}
	for _, p := range []string{"/api/requests?org=ACME", "/api/plans?org=ACME"} {
		if w := do(s, "GET", p, "", hdr); w.Code != http.StatusOK {
			t.Fatalf("%s code = %d body = %s", p, w.Code, w.Body)
		}
	}
}
