package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/inari111/hcq/internal/hc"
	"github.com/inari111/hcq/internal/queue"
	"github.com/inari111/hcq/internal/request"
	"github.com/inari111/hcq/internal/rex"
)

// markRex は org を Rex で動く org にする（<Root>/<org>/rex を置く）
func markRex(t *testing.T, s *Server, org string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(s.svc.Queues.Root, org, "rex"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

type itemsResp struct {
	Items       []queue.Item `json:"items"`
	WaitStopped []string     `json:"wait_stopped"`
}

func listItems(t *testing.T, s *Server, query string) itemsResp {
	t.Helper()
	w := do(s, "GET", "/api/items"+query, "", map[string]string{"X-Hcq-Token": s.Token()})
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d body = %s", w.Code, w.Body)
	}
	var got itemsResp
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

// 待ち受けが動いていない org を、一覧の応答に入れる。画面は、これを見出しの下に出す
func TestItemsReportWaitStopped(t *testing.T) {
	s, _, _ := setup(t)
	if got := listItems(t, s, ""); got.WaitStopped == nil || len(got.WaitStopped) != 0 {
		t.Fatalf("印の無い org だけのとき: %#v（空の配列で返す）", got.WaitStopped)
	}
	markRex(t, s, "acme")
	if got := listItems(t, s, ""); !slices.Equal(got.WaitStopped, []string{"acme"}) {
		t.Fatalf("wait_stopped = %v", got.WaitStopped)
	}
	if got := listItems(t, s, "?org=inari111"); len(got.WaitStopped) != 0 {
		t.Fatalf("org を inari111 に絞ったとき: %v", got.WaitStopped)
	}
	unlock, ok, err := queue.TryLock(s.svc.Queues.WaitLock("acme"))
	if err != nil || !ok {
		t.Fatalf("ok = %v err = %v", ok, err)
	}
	defer unlock()
	if got := listItems(t, s, ""); len(got.WaitStopped) != 0 {
		t.Fatalf("待ち受けが動いているとき: %v", got.WaitStopped)
	}
}

// Rex で動く org では、回答を hc send で送らない。知らせ直しても読まれない項目は、既定の一覧に区分を付けて戻す
func TestAnswerInRexOrgWaitsForCommander(t *testing.T) {
	s, it, ns := setup(t)
	markRex(t, s, "acme")
	hdr := map[string]string{"X-Hcq-Token": s.Token(), "Origin": "http://127.0.0.1:8765"}
	w := do(s, "POST", "/api/orgs/acme/items/"+it.ID+"/answer", `{"action":"choose","choice":"B"}`, hdr)
	var got queue.Item
	json.Unmarshal(w.Body.Bytes(), &got)
	if w.Code != http.StatusOK || got.Delivery == nil || got.Delivery.State != queue.DeliveryPending || ns.sent != 0 {
		t.Fatalf("code = %d delivery = %+v sent = %d", w.Code, got.Delivery, ns.sent)
	}
	// setup の項目は届け先が lead。org（acme）と違うので、知らせる待ち受けが無い項目として一覧に残る
	items := listItems(t, s, "?org=acme").Items
	if len(items) != 1 || items[0].Notice != queue.NoticeUnwatched {
		t.Fatalf("items = %+v", items)
	}

	st, _ := s.svc.Queues.Store("acme")
	mine, err := st.Add(queue.AddInput{Type: "review", Priority: "P2", Area: "blog", From: "acme", Title: "司令塔が出した項目"})
	if err != nil {
		t.Fatal(err)
	}
	if w := do(s, "POST", "/api/orgs/acme/items/"+mine.ID+"/answer", `{"action":"approve"}`, hdr); w.Code != http.StatusOK {
		t.Fatalf("code = %d body = %s", w.Code, w.Body)
	}
	ids := func() []string {
		var out []string
		for _, it := range listItems(t, s, "?org=acme").Items {
			out = append(out, it.ID)
		}
		return out
	}
	if got := ids(); slices.Contains(got, mine.ID) {
		t.Fatalf("回答した項目が、知らせる前から既定の一覧に残った: %v", got)
	}
	again := queue.AnnouncePolicy{Max: 3}
	for range 2 {
		if _, _, err := st.Announce(mine.ID, "acme", again); err != nil {
			t.Fatal(err)
		}
	}
	items = listItems(t, s, "?org=acme").Items
	i := slices.IndexFunc(items, func(it queue.Item) bool { return it.ID == mine.ID })
	if i < 0 || items[i].Notice != queue.NoticeUnread || items[i].Delivery.Attempts != 2 {
		t.Fatalf("知らせ直したあとの一覧: %+v", items)
	}
	// 届かなかった項目は、送り直しで、待ち受けがもう一度知らせるように戻す
	for range 2 {
		st.Announce(mine.ID, "acme", again)
	}
	w = do(s, "POST", "/api/orgs/acme/items/"+mine.ID+"/redeliver", "", hdr)
	json.Unmarshal(w.Body.Bytes(), &got)
	if w.Code != http.StatusOK || got.Delivery.State != queue.DeliveryPending || ns.sent != 0 {
		t.Fatalf("redeliver: code = %d delivery = %+v sent = %d", w.Code, got.Delivery, ns.sent)
	}
}

// Rex で動く org では、依頼を閉じても hc send で送らない
func TestCloseRequestInRexOrg(t *testing.T) {
	s, _, snd, m := setupProgress(t)
	markRex(t, s, "acme")
	r := addRequest(t, s, "acme", "記事 API の移行", "")
	w := do(s, "POST", "/api/orgs/acme/requests/"+r.ID+"/close", "", headers(m))
	var got request.Request
	json.Unmarshal(w.Body.Bytes(), &got)
	if w.Code != http.StatusOK || got.Delivery == nil || got.Delivery.State != request.DeliveryPending || len(snd.sent) != 0 {
		t.Fatalf("code = %d delivery = %+v sent = %v", w.Code, got.Delivery, snd.sent)
	}
}

// Rex で動く org の依頼の子は、Rex から読んで API に出す。読めなかったときは、その org の依頼にだけ children_error を付ける
func TestListRequestsRexChildren(t *testing.T) {
	s, f, _, m := setupProgress(t)
	if err := os.WriteFile(filepath.Join(s.svc.Queues.Root, "example", "rex"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	r := addRequest(t, s, "example", "hcq の改善", "")
	addRequest(t, s, "acme", "記事 API の移行", "")
	st, err := s.src.Requests("example")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.LinkChild(r.ID, "example-unit3", "block:u"); err != nil {
		t.Fatal(err)
	}
	rf := &rex.Fake{Sessions: []rex.FakeSession{{Name: "example", Tabs: []rex.FakeTab{
		rex.ClaudeTab("example-commander", "block:c", "idle", time.Now()),
		rex.ClaudeTab("example-unit3", "block:u", "working", time.Now()),
		rex.ClaudeTab("example-forgot", "block:f", "done", time.Now()),
	}}}}
	s.src.Rex = &rex.Reader{Client: rf}

	type resp struct {
		Requests []struct {
			Org           string
			Children      []hc.Terminal
			ChildrenFrom  string `json:"children_from"`
			ChildrenError string `json:"children_error"`
		}
		Unlinked []hc.Terminal
		HCError  string `json:"hc_error"`
		RexError string `json:"rex_error"`
	}
	get := func() resp {
		t.Helper()
		w := do(s, "GET", "/api/requests", "", headers(m))
		var got resp
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil {
			t.Fatalf("code = %d body = %s", w.Code, w.Body)
		}
		return got
	}
	byOrg := func(g resp, org string) (string, string, []hc.Terminal) {
		for _, v := range g.Requests {
			if v.Org == org {
				return v.ChildrenFrom, v.ChildrenError, v.Children
			}
		}
		t.Fatalf("%s の依頼が無い: %+v", org, g)
		return "", "", nil
	}

	g := get()
	from, cerr, kids := byOrg(g, "example")
	if from != "rex" || cerr != "" || len(kids) != 1 || kids[0].Name != "example-unit3" || kids[0].Rex == nil ||
		kids[0].Rex.Capture != "rex capture -s example -w example-unit3 --trim" {
		t.Errorf("Rex で動く org の子 = %s %q %+v", from, cerr, kids)
	}
	if from, _, _ := byOrg(g, "acme"); from != "hc" {
		t.Errorf("hc で動く org の children_from = %q", from)
	}
	if len(g.Unlinked) != 1 || g.Unlinked[0].Name != "example-forgot" || g.Unlinked[0].Org() != "example" {
		t.Errorf("紐づかない子 = %+v", g.Unlinked)
	}

	// Rex が読めなくても、hc で動く org の依頼には children_error を付けない
	rf.Err = errors.New("サーバーにつながらない")
	g = get()
	if _, cerr, _ := byOrg(g, "example"); cerr != "Rex から読めない: サーバーにつながらない" || g.RexError != "サーバーにつながらない" {
		t.Errorf("Rex が読めない: %q、rex_error %q", cerr, g.RexError)
	}
	if _, cerr, _ := byOrg(g, "acme"); cerr != "" || g.HCError != "" {
		t.Errorf("hc で動く org に読めないが付いた: %q、hc_error %q", cerr, g.HCError)
	}
	// hc では、Rex で動く org のことを聞かない
	for _, c := range f.Calls {
		if strings.Contains(c, "example") {
			t.Errorf("Rex で動く org のことを hc に聞いた: %v", f.Calls)
		}
	}

	// 全部の org に印があるときは、hc を 1 回も呼ばない
	rf.Err = nil
	markRex(t, s, "acme")
	f.Calls = nil
	g = get()
	if len(f.Calls) != 0 {
		t.Errorf("全部の org に印があるのに hc を呼んだ: %v", f.Calls)
	}
	if from, cerr, _ := byOrg(g, "acme"); from != "rex" || cerr != "" {
		t.Errorf("印を置いた acme: children_from %q、children_error %q", from, cerr)
	}
}

// ボード（/api/board）も、Rex で動く org の子を Rex から読んで列を決める。カードに添える依頼の記録（request）には、
// 進行中と同じく、子を読んだ先（children_from）と読めなかった理由（children_error）が入る。画面は、ボードで開いた依頼の
// 詳細の「子」の欄を、これで出す
func TestBoardRexChildren(t *testing.T) {
	s, f, _, m := setupProgress(t)
	markRex(t, s, "example")
	r := addRequest(t, s, "example", "hcq の改善", "")
	st, err := s.src.Requests("example")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.LinkChild(r.ID, "example-ask", "block:a"); err != nil {
		t.Fatal(err)
	}
	rf := &rex.Fake{Sessions: []rex.FakeSession{{Name: "example", Tabs: []rex.FakeTab{
		rex.ClaudeTab("example-commander", "block:c", "idle", time.Now()),
		rex.ClaudeTab("example-ask", "block:a", "blocked", time.Now()),
		rex.ClaudeTab("example-sleep", "block:s", "working", time.Now()),
		rex.ClaudeTab("example-forgot", "block:f", "idle", time.Now()),
	}}}}
	s.src.Rex = &rex.Reader{Client: rf}

	type card struct {
		Kind, Org, ID, Column, Action string
		Children                      []struct {
			Name   string
			Live   bool
			Status string
		}
		Request *struct {
			ChildrenFrom  string        `json:"children_from"`
			ChildrenError string        `json:"children_error"`
			Children      []hc.Terminal `json:"children"`
		}
	}
	type resp struct {
		Cards       []card
		ChildErrors map[string]string `json:"child_errors"`
	}
	get := func() resp {
		t.Helper()
		w := do(s, "GET", "/api/board?org=example", "", headers(m))
		var got resp
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil {
			t.Fatalf("code = %d body = %s", w.Code, w.Body)
		}
		return got
	}
	cards := func(g resp) []string {
		var out []string
		for _, c := range g.Cards {
			out = append(out, c.Column+" "+c.Kind+" "+c.Org+"/"+c.ID)
		}
		slices.Sort(out)
		return out
	}

	// 子が blocked の依頼は要確認。紐づかない子は、working なら作業中、ほか（idle）は要確認。司令塔は出ない
	f.Calls = nil
	g := get()
	want := []string{"check child example/example-forgot", "check request example/" + r.ID, "working child example/example-sleep"}
	if !slices.Equal(cards(g), want) || len(g.ChildErrors) != 0 {
		t.Fatalf("cards = %v errors = %v\nwant %v", cards(g), g.ChildErrors, want)
	}
	if len(f.Calls) != 0 {
		t.Errorf("Rex で動く org だけのボードで hc を呼んだ: %v", f.Calls)
	}
	c := g.Cards[slices.IndexFunc(g.Cards, func(c card) bool { return c.Kind == "request" })]
	if c.Action != "answer-child" || len(c.Children) != 1 || c.Children[0].Name != "example-ask" || !c.Children[0].Live || c.Children[0].Status != "blocked" {
		t.Errorf("子が blocked の依頼のカード: %+v", c)
	}
	if c.Request == nil || c.Request.ChildrenFrom != "rex" || c.Request.ChildrenError != "" || len(c.Request.Children) != 1 ||
		c.Request.Children[0].Rex == nil || c.Request.Children[0].Rex.Capture != "rex capture -s example -w example-ask --trim" {
		t.Errorf("カードに添えた依頼の記録: %+v", c.Request)
	}

	// Rex から読めないときは、org を child_errors に入れ、依頼の記録にも理由を付ける。子で決まる列（要確認）にしない
	rf.Err = errors.New("サーバーにつながらない")
	g = get()
	if g.ChildErrors["example"] != "サーバーにつながらない" || !slices.Equal(cards(g), []string{"working request example/" + r.ID}) {
		t.Fatalf("Rex が読めない: cards = %v errors = %v", cards(g), g.ChildErrors)
	}
	if c := g.Cards[0]; c.Request == nil || c.Request.ChildrenError != "Rex から読めない: サーバーにつながらない" {
		t.Errorf("Rex が読めないときの依頼の記録: %+v", c.Request)
	}
}
